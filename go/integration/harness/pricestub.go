package harness

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"
)

// ListTier is a long context tier of a price of the hub list.
type ListTier struct {
	AboveInputTokens int     `json:"above_input_tokens"`
	InputUsd         string  `json:"input_usd"`
	OutputUsd        string  `json:"output_usd"`
	CacheReadUsd     *string `json:"cache_read_usd"`
	CacheWriteUsd    *string `json:"cache_write_usd"`
}

// ListPrice is one price of the hub list (operation modelPrices of the hub).
type ListPrice struct {
	Provider      string     `json:"provider"`
	Model         string     `json:"model"`
	ModelOwner    bool       `json:"model_owner"`
	ValidFrom     *int64     `json:"valid_from"`
	InputUsd      string     `json:"input_usd"`
	OutputUsd     string     `json:"output_usd"`
	CacheReadUsd  *string    `json:"cache_read_usd"`
	CacheWriteUsd *string    `json:"cache_write_usd"`
	Tiers         []ListTier `json:"tiers"`
}

// NewListPrice is a price with no date, no cache prices and no tiers; the output price is 10.
func NewListPrice(provider, model, input string) ListPrice {
	return ListPrice{Provider: provider, Model: model, InputUsd: input, OutputUsd: "10", Tiers: []ListTier{}}
}

// PriceList is the body of the hub list, last checked at checkedAt.
func PriceList(t testing.TB, checkedAt time.Time, prices ...ListPrice) []byte {
	t.Helper()
	return []byte(JSON(t, map[string]any{"checked_at": checkedAt.Unix(), "prices": prices}))
}

// BundledList writes body as a bundled price list file and returns the option that points a server at it. With no
// body, the file does not exist: a server with no bundled list.
func BundledList(t testing.TB, body []byte) ServerOption {
	t.Helper()
	path := filepath.Join(t.TempDir(), "model-prices.json")
	if body != nil {
		if err := os.WriteFile(path, body, 0o600); err != nil {
			t.Fatalf("write the bundled list: %v", err)
		}
	}
	return WithEnv("CTXFLOW_PRICE_LIST_FILE", path)
}

// PriceReply is what the price stub answers.
type PriceReply struct {
	Status     int
	Body       []byte
	ETag       string
	RetryAfter string
}

// PriceStub stands for the price hub: it gives the reply it was told to and records every request.
type PriceStub struct {
	URL    string
	server *httptest.Server

	mu          sync.Mutex
	reply       PriceReply
	ifNoneMatch []string
}

// StartPriceStub starts a stub that answers 503 until Reply, and stops it when the test ends.
func StartPriceStub(t testing.TB) *PriceStub {
	t.Helper()
	p := &PriceStub{reply: PriceReply{Status: http.StatusServiceUnavailable}}
	p.server = httptest.NewServer(http.HandlerFunc(p.handle))
	p.URL = p.server.URL
	t.Cleanup(p.Close)
	return p
}

func (p *PriceStub) handle(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	p.ifNoneMatch = append(p.ifNoneMatch, r.Header.Get("If-None-Match"))
	reply := p.reply
	p.mu.Unlock()
	if r.Method != http.MethodGet || r.URL.Path != "/v1/model-prices" {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	for name, value := range map[string]string{"ETag": reply.ETag, "Retry-After": reply.RetryAfter} {
		if value != "" {
			w.Header().Set(name, value)
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(reply.Status)
	_, _ = w.Write(reply.Body)
}

// Reply changes what the next requests get.
func (p *PriceStub) Reply(reply PriceReply) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.reply = reply
}

// Calls are the If-None-Match headers of the requests received so far, one per request ("" when it had none).
func (p *PriceStub) Calls() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.ifNoneMatch)
}

// Close turns the stub off.
func (p *PriceStub) Close() { p.server.Close() }
