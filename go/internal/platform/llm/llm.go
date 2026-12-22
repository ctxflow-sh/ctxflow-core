// Package llm asks a language model for one answer in JSON, on OpenAI, on Anthropic or on a server with the OpenAI API.
//
// One call is one request to the provider: nothing is retried here (an openai_compatible server that refuses the
// response format gets a second, different request; see Complete). A failed call returns an *Error. No error holds the API
// key, the prompt nor the body of a response. The package logs nothing.
//
// The base URL of an openai_compatible server is named by a user, so every connection is checked (package egress):
// only public addresses, unless Config.AllowPrivate says otherwise. No proxy of the environment is used and no
// redirect is followed, because either would carry the key to an address that was not checked.
package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/egress"
)

// Provider names the API a client speaks.
type Provider string

// The providers.
const (
	OpenAI           Provider = "openai"
	Anthropic        Provider = "anthropic"
	OpenAICompatible Provider = "openai_compatible"
)

const (
	openAIBaseURL    = "https://api.openai.com/v1"
	anthropicBaseURL = "https://api.anthropic.com/v1"
)

// The failures of a call; use errors.Is on the error of the call.
var (
	ErrKeyRejected    = errors.New("the provider rejected the API key")
	ErrModelNotFound  = errors.New("the provider has no such model")
	ErrRateLimited    = errors.New("the provider limits the rate of requests")
	ErrTimeout        = errors.New("the provider did not answer in time")
	ErrInvalidAnswer  = errors.New("the answer of the model does not match the schema")
	ErrRefusedAddress = errors.New("the address of the model endpoint is not allowed")
	ErrUnavailable    = errors.New("the provider is not available")
	ErrRejected       = errors.New("the request was rejected")
)

// Error is a failed call.
type Error struct {
	// Kind is one of the Err values of this package, or context.Canceled.
	Kind error
	// Status is the HTTP status of the provider; zero when there was none.
	Status int
	// RetryAfter is how long the provider asks to wait; zero when it did not say.
	RetryAfter time.Duration
	// Usage is what an answer that was refused had already cost; zero when not known.
	Usage Usage
}

// Error implements error.
func (e *Error) Error() string {
	if e.Status != 0 {
		return fmt.Sprintf("%s (HTTP %d)", e.Kind, e.Status)
	}
	return e.Kind.Error()
}

// Unwrap returns the kind of the failure.
func (e *Error) Unwrap() error { return e.Kind }

// Config says where the model is.
type Config struct {
	Provider Provider
	// BaseURL is the URL of an openai_compatible server, with its version path (for example
	// "http://localhost:11434/v1"); empty for the other providers.
	BaseURL string
	// AllowPrivate is the setting of the operator that lets an openai_compatible server be on a private or loopback
	// address, also over plain http. Link-local and cloud metadata addresses stay refused.
	AllowPrivate bool
}

// Request is one question to a model.
type Request struct {
	Model  string
	Prompt string
	// Schema is the JSON Schema of the answer, which must be an object. For the providers to accept it, keep to their
	// common subset: every property required, additionalProperties false, enum for a closed set of values, and no
	// numeric, length or array size constraints.
	Schema json.RawMessage
}

// Usage is the number of tokens of a call, as the provider counts them.
type Usage struct {
	InputTokens  int
	OutputTokens int
}

// Response is the answer of a model.
type Response struct {
	// Object is a JSON object that matches the schema of the request.
	Object json.RawMessage
	Usage  Usage
}

// Client calls one provider with one key.
type Client struct {
	provider Provider
	base     string
	// key is a function so that printing a Client, at any depth and with any verb, cannot show it.
	key  func() string
	http *http.Client
}

// New returns a client. The key may be empty for an openai_compatible server that asks for none.
func New(cfg Config, apiKey string) (*Client, error) {
	base, allow, err := endpoint(cfg)
	if err != nil {
		return nil, err
	}
	apiKey = strings.TrimSpace(apiKey)
	if apiKey == "" && cfg.Provider != OpenAICompatible {
		return nil, &Error{Kind: ErrKeyRejected}
	}
	return &Client{
		provider: cfg.Provider,
		base:     base,
		key:      func() string { return apiKey },
		http: &http.Client{
			Transport: &http.Transport{
				DialContext:         egress.DialContext(allow),
				ForceAttemptHTTP2:   true,
				TLSHandshakeTimeout: 10 * time.Second,
				IdleConnTimeout:     90 * time.Second,
			},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}, nil
}

// endpoint returns the base URL of the provider and the addresses its connections may reach.
func endpoint(cfg Config) (string, egress.Policy, error) {
	switch cfg.Provider {
	case OpenAI, Anthropic:
		if cfg.BaseURL != "" {
			return "", nil, fmt.Errorf("the provider %s takes no base URL: %w", cfg.Provider, ErrRejected)
		}
		if cfg.Provider == OpenAI {
			return openAIBaseURL, egress.PublicAddr, nil
		}
		return anthropicBaseURL, egress.PublicAddr, nil
	case OpenAICompatible:
		return compatibleEndpoint(cfg)
	default:
		return "", nil, fmt.Errorf("unknown provider %q: %w", cfg.Provider, ErrRejected)
	}
}

func compatibleEndpoint(cfg Config) (string, egress.Policy, error) {
	// The URL is left out of the errors: it may hold a secret.
	u, err := url.Parse(strings.TrimSpace(cfg.BaseURL))
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", nil, fmt.Errorf("the base URL must be an absolute URL without credentials, query or fragment: %w", ErrRejected)
	}
	if u.Scheme != "https" && (u.Scheme != "http" || !cfg.AllowPrivate) {
		return "", nil, fmt.Errorf("the base URL must use https: %w", ErrRefusedAddress)
	}
	allow := egress.PublicAddr
	if cfg.AllowPrivate {
		allow = egress.PublicOrPrivateAddr
	}
	return strings.TrimRight(u.String(), "/"), allow, nil
}

// Complete sends the prompt to the model and returns its answer, checked against the schema. The deadline is the one of
// ctx. An openai_compatible server that answers 400 or 422 to the structured response format is asked once more without
// it, with the schema in the prompt only; the answer is checked in the same way.
func (c *Client) Complete(ctx context.Context, req Request) (Response, error) {
	if req.Model == "" || req.Prompt == "" {
		return Response{}, &Error{Kind: ErrRejected}
	}
	schema, err := compileSchema(req.Schema)
	if err != nil {
		return Response{}, &Error{Kind: ErrRejected}
	}
	var text string
	var usage Usage
	if c.provider == Anthropic {
		text, usage, err = c.askAnthropic(ctx, req)
	} else {
		text, usage, err = c.askOpenAI(ctx, req)
	}
	if err != nil {
		return Response{}, err
	}
	object, ok := checkAnswer(schema, text)
	if !ok {
		return Response{}, &Error{Kind: ErrInvalidAnswer, Status: http.StatusOK, Usage: usage}
	}
	return Response{Object: object, Usage: usage}, nil
}

// Check asks the provider for its list of models, which costs nothing, and returns nil when the key is accepted. A
// server that lists its models without a key accepts any key here.
func (c *Client) Check(ctx context.Context) error {
	var list struct {
		Data []json.RawMessage `json:"data"`
	}
	err := c.send(ctx, http.MethodGet, "/models", nil, &list)
	var failed *Error
	// A 404 here is a wrong base URL, not a model.
	if errors.As(err, &failed) && failed.Kind == ErrModelNotFound {
		failed.Kind = ErrUnavailable
	}
	if err == nil && list.Data == nil {
		return &Error{Kind: ErrUnavailable, Status: http.StatusOK}
	}
	return err
}
