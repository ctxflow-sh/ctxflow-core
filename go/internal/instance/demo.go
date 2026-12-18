package instance

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/demoagent"
)

const (
	// demoCallTimeout is the longest a call to the demo agent service may take.
	demoCallTimeout = 2 * time.Second
	// demoHealthTTL is how long the answer of the service health is kept.
	demoHealthTTL = 60 * time.Second
	// demoProtocol is the version of the protocol between the core and the demo agent service.
	demoProtocol = 1
)

// demoProbe asks the demo agent service whether it can chat (its health), and keeps the answer for a minute.
type demoProbe struct {
	client *http.Client
	now    func() time.Time

	mu   sync.Mutex
	url  string
	at   time.Time
	chat bool
}

func newDemoProbe() *demoProbe {
	return &demoProbe{
		client: &http.Client{
			Timeout:       demoCallTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("the demo agent redirected") },
		},
		now: time.Now,
	}
}

// chatOf is whether the service has its AI keys: false when it cannot be reached or answers badly.
func (p *demoProbe) chatOf(ctx context.Context, d demoagent.Config) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.now()
	if p.url == d.URL && now.Sub(p.at) < demoHealthTTL {
		return p.chat
	}
	p.url, p.at, p.chat = d.URL, now, p.health(ctx, d)
	return p.chat
}

// health is GET {url}/v1/health with the shared secret.
func (p *demoProbe) health(ctx context.Context, d demoagent.Config) bool {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, d.URL+"/v1/health", nil)
	if err != nil {
		return false
	}
	req.Header.Set("Authorization", "Bearer "+d.Secret)
	res, err := p.client.Do(req)
	if err != nil {
		return false
	}
	defer func() { _ = res.Body.Close() }() // the answer is read; nothing to report on close
	if res.StatusCode < 200 || res.StatusCode > 299 {
		return false
	}
	var body struct {
		Protocol *int  `json:"protocol"`
		Chat     *bool `json:"chat"`
	}
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		return false
	}
	return body.Protocol != nil && *body.Protocol == demoProtocol && body.Chat != nil && *body.Chat
}
