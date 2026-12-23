// Package llm asks a language model for one answer in JSON, on OpenAI, on Anthropic or on a server with the API of one
// of them ("compatible").
//
// One call is one request to the provider: nothing is retried here (a compatible server that refuses the response
// format gets a second, different request; see Complete). A failed call returns an *Error. No error holds the API
// key, the prompt nor the body of a response. The package logs nothing.
//
// The base URL of a compatible server is named by a user, so every connection is checked (package egress):
// only public addresses, unless Config.AllowPrivate says otherwise. No proxy of the environment is used and no
// redirect is followed, because either would carry the key to an address that was not checked. A connection carries one
// request and is not read before that request, so net/http has no unexpected bytes of a server to write to the log.
package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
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
	// AnthropicCompatible is a server with the Messages API of Anthropic.
	AnthropicCompatible Provider = "anthropic_compatible"
)

// Compatible reports whether the server is one that a user names: it has its own base URL and may ask for no key.
func (p Provider) Compatible() bool { return p == OpenAICompatible || p == AnthropicCompatible }

// messagesAPI reports whether the provider speaks the Messages API of Anthropic.
func (p Provider) messagesAPI() bool { return p == Anthropic || p == AnthropicCompatible }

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
	// ErrRefusal is a model that declines to answer. It is also an ErrInvalidAnswer.
	ErrRefusal = fmt.Errorf("the model refused to answer: %w", ErrInvalidAnswer)
)

// Error is a failed call.
type Error struct {
	// Kind is one of the Err values of this package, or context.Canceled.
	Kind error
	// Status is the HTTP status of the provider; zero when there was none.
	Status int
	// RetryAfter is how long the provider asks to wait; zero when it did not say.
	RetryAfter time.Duration
	// Usage is what the failed call had already cost; zero when not known.
	Usage Usage
	// aboutFormat marks a refusal of the structured response format.
	aboutFormat bool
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
	// BaseURL is the URL of a compatible server, with its version path (for example "http://localhost:11434/v1");
	// empty for the other providers.
	BaseURL string
	// AllowPrivate is the setting of the operator that lets a compatible server be on a private or loopback
	// address, also over plain http. Link-local and cloud metadata addresses stay refused.
	AllowPrivate bool
}

const (
	// defaultMaxOutputTokens is the ceiling of an answer, thinking included.
	defaultMaxOutputTokens = 16000
	// defaultTimeout is the deadline of a call whose context has none.
	defaultTimeout = 5 * time.Minute
)

// Request is one question to a model. Printing or logging it does not show the prompt, but a value held in an
// unexported field of another struct can still be printed: never log such a struct.
type Request struct {
	Model  string
	Prompt string
	// Schema is the JSON Schema of the answer, which must be an object. For the providers to accept it, keep to their
	// common subset: every property required, additionalProperties false, enum for a closed set of values, and no
	// numeric, length or array size constraints.
	Schema json.RawMessage
	// MaxOutputTokens is the most tokens the answer may take. Zero means no limit for an openai_compatible server,
	// which may refuse a request whose prompt and limit do not fit in the context of the model, and 16000 for the
	// others: the Messages API asks for a limit.
	MaxOutputTokens int
}

// Format implements fmt.Formatter, for every verb.
func (r Request) Format(f fmt.State, _ rune) {
	_, _ = fmt.Fprintf(f, "llm.Request{Model:%q Prompt:[redacted] Schema:[redacted] MaxOutputTokens:%d}", r.Model, r.MaxOutputTokens)
}

// LogValue implements slog.LogValuer.
func (r Request) LogValue() slog.Value { return slog.StringValue(fmt.Sprint(r)) }

// Usage is the number of tokens of a call, as the provider counts them.
type Usage struct {
	InputTokens  int
	OutputTokens int
}

// Response is the answer of a model. Printing or logging it does not show the answer.
type Response struct {
	// Object is a JSON object that matches the schema of the request.
	Object json.RawMessage
	Usage  Usage
}

// Format implements fmt.Formatter, for every verb.
func (r Response) Format(f fmt.State, _ rune) {
	_, _ = fmt.Fprintf(f, "llm.Response{Object:[redacted] Usage:{InputTokens:%d OutputTokens:%d}}", r.Usage.InputTokens, r.Usage.OutputTokens)
}

// LogValue implements slog.LogValuer.
func (r Response) LogValue() slog.Value { return slog.StringValue(fmt.Sprint(r)) }

// Client calls one provider with one key.
type Client struct {
	provider Provider
	base     string
	// key is a function so that printing a Client, at any depth and with any verb, cannot show it.
	key  func() string
	http *http.Client
}

// New returns a client. The key may be empty for a compatible server that asks for none.
func New(cfg Config, apiKey string) (*Client, error) {
	base, allow, err := endpoint(cfg)
	if err != nil {
		return nil, err
	}
	apiKey = strings.TrimSpace(apiKey)
	if apiKey == "" && !cfg.Provider.Compatible() {
		return nil, &Error{Kind: ErrKeyRejected}
	}
	return &Client{
		provider: cfg.Provider,
		base:     base,
		key:      func() string { return apiKey },
		http:     newHTTPClient(allow),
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
			return openAIBaseURL, egress.PublicEndpointAddr, nil
		}
		return anthropicBaseURL, egress.PublicEndpointAddr, nil
	case OpenAICompatible, AnthropicCompatible:
		return compatibleEndpoint(cfg)
	default:
		return "", nil, fmt.Errorf("unknown provider %q: %w", cfg.Provider, ErrRejected)
	}
}

func compatibleEndpoint(cfg Config) (string, egress.Policy, error) {
	// The URL is left out of the errors: it may hold a secret.
	u, err := url.Parse(strings.TrimSpace(cfg.BaseURL))
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return "", nil, fmt.Errorf("the base URL must be an absolute URL without credentials, query or fragment: %w", ErrRejected)
	}
	if u.Scheme != "https" && (u.Scheme != "http" || !cfg.AllowPrivate) {
		return "", nil, fmt.Errorf("the base URL must use https: %w", ErrRefusedAddress)
	}
	allow := egress.PublicEndpointAddr
	if cfg.AllowPrivate {
		allow = egress.PublicOrPrivateAddr
	}
	return strings.TrimRight(u.String(), "/"), allow, nil
}

// CheckEndpoint reports whether a client for cfg may connect: ErrRefusedAddress for an address or a scheme that is not
// allowed, ErrRejected for a configuration that names no endpoint. A host that does not resolve now is accepted: every
// connection checks the address again.
func CheckEndpoint(ctx context.Context, cfg Config) error {
	base, allow, err := endpoint(cfg)
	if err != nil {
		return err
	}
	u, err := url.Parse(base)
	if err != nil {
		return &Error{Kind: ErrRejected}
	}
	if _, err := egress.Resolve(ctx, u.Hostname(), allow); errors.Is(err, egress.ErrRefused) {
		return &Error{Kind: ErrRefusedAddress}
	}
	return nil
}

// Complete sends the prompt to the model and returns its answer, checked against the schema. The deadline is the one of
// ctx, or five minutes when it has none. A compatible server whose 400 or 422 is about the structured response
// format, or whose 400 refuses a field without naming it, is asked once more without it, with the schema in the prompt only; the answer is checked in the same way.
func (c *Client) Complete(ctx context.Context, req Request) (Response, error) {
	if req.Model == "" || req.Prompt == "" {
		return Response{}, &Error{Kind: ErrRejected}
	}
	schema, err := compileSchema(req.Schema)
	if err != nil {
		return Response{}, &Error{Kind: ErrRejected}
	}
	if req.MaxOutputTokens <= 0 && c.provider != OpenAICompatible {
		req.MaxOutputTokens = defaultMaxOutputTokens
	}
	ctx, cancel := withDeadline(ctx)
	defer cancel()
	var text string
	var usage Usage
	if c.provider.messagesAPI() {
		text, usage, err = c.askAnthropic(ctx, req)
	} else {
		text, usage, err = c.askOpenAI(ctx, req)
	}
	if err != nil {
		return Response{}, err
	}
	object, ok := checkAnswer(schema, text)
	if !ok && c.provider.Compatible() {
		object, ok = findAnswer(schema, text)
	}
	if !ok {
		return Response{}, &Error{Kind: ErrInvalidAnswer, Status: http.StatusOK, Usage: usage}
	}
	return Response{Object: object, Usage: usage}, nil
}

// Check asks the provider for its list of models, which costs nothing, and returns nil when the key is accepted. A
// server that lists its models without a key accepts any key here.
func (c *Client) Check(ctx context.Context) error {
	ctx, cancel := withDeadline(ctx)
	defer cancel()
	_, err := c.modelPage(ctx, "")
	return err
}

// withDeadline gives ctx the default deadline when it has none.
func withDeadline(ctx context.Context) (context.Context, context.CancelFunc) {
	if _, set := ctx.Deadline(); set {
		return context.WithCancel(ctx)
	}
	return context.WithTimeout(ctx, defaultTimeout)
}
