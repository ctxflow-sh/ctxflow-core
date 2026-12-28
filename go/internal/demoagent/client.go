package demoagent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
)

const (
	// callTimeout is the longest a call to the demo agent service may take.
	callTimeout = 2 * time.Second
	// healthTTL is how long the answer of the service health is kept.
	healthTTL = time.Minute
	// protocolVersion is the version of the protocol between the core and the service.
	protocolVersion = 1
	// maxAnswer bounds what is read from the service.
	maxAnswer = 1 << 20
)

// ProjectState is the registration state of a project in the service.
type ProjectState struct {
	// Registered is whether the service knows the project.
	Registered bool
	// NeedsKey is true when the service has no ingest key for the project.
	NeedsKey bool
	// NeedsReadKey is true when the service has no read key for the project, or it expires soon.
	NeedsReadKey bool
}

// ReadAccess is what lets the service read a project through the MCP server: a service key and its expiry.
type ReadAccess struct {
	Key       string `json:"key"`
	ExpiresAt string `json:"expiresAt"`
}

// Registration is what the core sends to register a project: where and with which keys the service works. A key is
// sent only when the service needs it.
type Registration struct {
	TenantID      string      `json:"tenantId"`
	EnvironmentID string      `json:"environmentId"`
	IngestKey     string      `json:"ingestKey,omitempty"`
	OTLPEndpoint  string      `json:"otlpEndpoint"`
	ReadAccess    *ReadAccess `json:"readAccess,omitempty"`
}

// Client calls the demo agent service with the shared secret. Any failure is UNAVAILABLE. It never logs the secret or
// a key: only the path and the status.
type Client struct {
	cfg  Config
	http *http.Client
	log  *slog.Logger
	now  func() time.Time

	mu         sync.Mutex
	healthAt   time.Time
	healthURL  string
	healthChat bool
}

// NewClient returns a Client of the service in cfg.
func NewClient(cfg Config, log *slog.Logger) *Client {
	return &Client{
		cfg: cfg,
		http: &http.Client{
			Timeout:       callTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("the demo agent redirected") },
		},
		log: log,
		now: time.Now,
	}
}

func unavailable(message string) error { return apierr.New(apierr.Unavailable, message) }

// call sends the request and decodes the answer into out. The body is JSON when it is not nil.
func (c *Client) call(ctx context.Context, method, path string, body, out any) error {
	var reader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return unavailable("The demo agent is not reachable")
		}
		reader = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.cfg.URL+path, reader)
	if err != nil {
		return unavailable("The demo agent is not reachable")
	}
	req.Header.Set("Authorization", "Bearer "+c.cfg.Secret)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.http.Do(req)
	if err != nil {
		c.log.Error("demo-agent.unreachable", "path", path, "error", errors.Unwrap(err))
		return unavailable("The demo agent is not reachable")
	}
	defer func() { _ = res.Body.Close() }() // the answer is read; nothing to report on close
	if res.StatusCode < 200 || res.StatusCode > 299 {
		c.log.Warn("demo-agent.refused", "path", path, "status", res.StatusCode)
		return unavailable("The demo agent refused the request")
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, maxAnswer)).Decode(out); err != nil {
		c.log.Warn("demo-agent.bad_response", "path", path)
		return unavailable("The demo agent answered badly")
	}
	return nil
}

// Chat is whether the service has its AI keys: its health, kept for a minute. It is false when the service cannot be
// reached or answers badly. The answer is shared by every caller, so a caller that goes away does not cancel the call
// (the timeout of the client bounds it).
func (c *Client) Chat(ctx context.Context) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	if c.healthURL == c.cfg.URL && now.Sub(c.healthAt) < healthTTL {
		return c.healthChat
	}
	var h struct {
		Protocol *int  `json:"protocol"`
		Chat     *bool `json:"chat"`
	}
	chat := c.call(context.WithoutCancel(ctx), http.MethodGet, "/v1/health", nil, &h) == nil &&
		h.Protocol != nil && *h.Protocol == protocolVersion && h.Chat != nil && *h.Chat
	c.healthURL, c.healthAt, c.healthChat = c.cfg.URL, now, chat
	return chat
}

// stateBody is the answer of the project endpoints.
type stateBody struct {
	Registered   *bool `json:"registered"`
	NeedsKey     *bool `json:"needsKey"`
	NeedsReadKey *bool `json:"needsReadKey"`
}

func (b stateBody) state() (ProjectState, error) {
	if b.Registered == nil || b.NeedsKey == nil {
		return ProjectState{}, unavailable("The demo agent answered badly")
	}
	return ProjectState{Registered: *b.Registered, NeedsKey: *b.NeedsKey, NeedsReadKey: b.NeedsReadKey != nil && *b.NeedsReadKey}, nil
}

// ProjectState is `GET /v1/projects/{projectId}`: whether the service has a key for the project.
func (c *Client) ProjectState(ctx context.Context, projectID string) (ProjectState, error) {
	var b stateBody
	if err := c.call(ctx, http.MethodGet, "/v1/projects/"+url.PathEscape(projectID), nil, &b); err != nil {
		return ProjectState{}, err
	}
	return b.state()
}

// Register is `PUT /v1/projects/{projectId}`: registers the project and its keys.
func (c *Client) Register(ctx context.Context, projectID string, r Registration) (ProjectState, error) {
	var b stateBody
	if err := c.call(ctx, http.MethodPut, "/v1/projects/"+url.PathEscape(projectID), r, &b); err != nil {
		return ProjectState{}, err
	}
	return b.state()
}
