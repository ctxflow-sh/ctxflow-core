package harness

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
)

// socialSignIn is the route that starts a sign-in with a social provider.
const socialSignIn = "/api/v1/auth/sign-in/social"

// SocialProfile is the account a person has at the fake provider.
type SocialProfile struct {
	Subject       string `json:"sub"`
	Email         string `json:"email"`
	EmailVerified bool   `json:"email_verified"`
	Name          string `json:"name"`
	Picture       string `json:"picture"`
}

// FakeSocial is a fake identity provider that stands in for Google. It answers the token and the userinfo endpoints; the
// code it gives is also the access token. A server uses it when it is built with the testbuild tag (see Options).
type FakeSocial struct {
	url      string
	mu       sync.Mutex
	profiles map[string]SocialProfile
}

// NewFakeSocial starts the fake provider and stops it when the test ends.
func NewFakeSocial(t testing.TB) *FakeSocial {
	t.Helper()
	f := &FakeSocial{profiles: map[string]SocialProfile{}}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /google/token", f.token)
	mux.HandleFunc("GET /google/userinfo", f.userinfo)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	f.url = server.URL
	return f
}

// Options turn the Google sign-in of a server on, against this provider.
func (f *FakeSocial) Options() ServerOption {
	return WithEnvMap(map[string]string{
		"CTXFLOW_GOOGLE_CLIENT_ID": "it-client", "CTXFLOW_GOOGLE_CLIENT_SECRET": "it-secret",
		"CTXFLOW_TEST_SOCIAL_URL": f.url,
	})
}

// SignIn signs in to s as the owner of profile, as a browser does: it starts the sign-in with the given headers, goes
// back from the provider with a code and returns the answer of the callback of the server.
func (f *FakeSocial) SignIn(t testing.TB, s *Server, headers map[string]string, profile SocialProfile) Resp {
	t.Helper()
	started := APIWithHeaders(t, s, Anonymous, headers, http.MethodPost, socialSignIn,
		map[string]any{"provider": "google", "callbackURL": "/"}).RequireStatus(t, http.StatusOK)
	authorize := parseAddress(t, redirectAnswer(t, started))
	if got := authorize.Scheme + "://" + authorize.Host + authorize.Path; got != f.url+"/google/authorize" {
		t.Fatalf("the sign-in goes to %s, want the fake provider", got)
	}
	code := RandomToken(24)
	f.mu.Lock()
	f.profiles[code] = profile
	f.mu.Unlock()
	callback := authorize.Query().Get("redirect_uri") + "?" +
		url.Values{"code": {code}, "state": {authorize.Query().Get("state")}}.Encode()
	return GetNoFollow(t, callback, map[string]string{"Cookie": started.SessionCookie()})
}

func (f *FakeSocial) token(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, map[string]any{"access_token": r.FormValue("code"), "token_type": "Bearer", "expires_in": 3600})
}

func (f *FakeSocial) userinfo(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	profile, ok := f.profiles[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")]
	f.mu.Unlock()
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	writeJSON(w, profile)
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(v); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}
