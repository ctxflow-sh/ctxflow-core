package harness

import (
	"crypto/rand"
	"crypto/rsa"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/go-jose/go-jose/v4"
)

// oidcKeyID is the id of the signing key the fake OpenID Connect provider publishes.
const oidcKeyID = "it-oidc-key"

// FakeOIDC is a fake OpenID Connect identity provider: it serves its discovery document and its JWKS on a loopback
// address, and records what it was asked. Its issuer is URL.
type FakeOIDC struct {
	// URL is the base URL of the provider, http://127.0.0.1:<port>.
	URL string

	mu          sync.Mutex
	document    map[string]any
	unpublished bool
	requests    []string
}

// NewFakeOIDC starts the provider with a complete discovery document and stops it when the test ends.
func NewFakeOIDC(t testing.TB) *FakeOIDC {
	t.Helper()
	private, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("oidc key: %v", err)
	}
	keys := jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &private.PublicKey, KeyID: oidcKeyID, Algorithm: string(jose.RS256), Use: "sig"}}}
	f := &FakeOIDC{}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/openid-configuration", f.discovery)
	mux.HandleFunc("GET /jwks", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, keys) })
	server := httptest.NewServer(f.record(mux))
	t.Cleanup(server.Close)
	f.URL = server.URL
	f.document = map[string]any{
		"issuer": f.URL, "authorization_endpoint": f.URL + "/authorize", "token_endpoint": f.URL + "/token", "jwks_uri": f.URL + "/jwks",
	}
	return f
}

// Set replaces a field of the discovery document; a nil value removes the field.
func (f *FakeOIDC) Set(field string, value any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if value == nil {
		delete(f.document, field)
		return
	}
	f.document[field] = value
}

// Unpublish makes the provider answer 404 for its discovery document.
func (f *FakeOIDC) Unpublish() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.unpublished = true
}

// Requests are the requests received so far, each as its request line, headers and body.
func (f *FakeOIDC) Requests() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.requests)
}

func (f *FakeOIDC) record(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var seen strings.Builder
		seen.WriteString(r.Method + " " + r.URL.String() + "\n")
		_ = r.Header.Write(&seen)
		_, _ = io.Copy(&seen, r.Body)
		f.mu.Lock()
		f.requests = append(f.requests, seen.String())
		f.mu.Unlock()
		next.ServeHTTP(w, r)
	})
}

func (f *FakeOIDC) discovery(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	unpublished, document := f.unpublished, maps.Clone(f.document)
	f.mu.Unlock()
	if unpublished {
		http.NotFound(w, r)
		return
	}
	writeJSON(w, document)
}
