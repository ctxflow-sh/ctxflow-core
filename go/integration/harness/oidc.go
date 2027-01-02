package harness

import (
	"bytes"
	"crypto"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
)

// oidcKeyID is the id of the signing key the fake OpenID Connect provider publishes.
const oidcKeyID = "it-oidc-key"

// The signing algorithms of the id_token of an OIDCLogin; the zero value is RS256.
const (
	// OIDCAlgNone is an unsigned token.
	OIDCAlgNone = "none"
	// OIDCAlgHS256 signs with the client secret.
	OIDCAlgHS256 = "HS256"
)

// OIDCLogin is what the provider answers to the authorization requests it receives. The zero value signs in with a
// token that a client accepts as far as the protocol goes, but that names no person: set "sub" and "email".
type OIDCLogin struct {
	// Claims are laid over the defaults of the id_token (iss, aud, sub, iat, exp, nonce, email_verified); a nil
	// value removes a claim.
	Claims map[string]any
	// Alg is the alg of the token: "" (RS256), OIDCAlgNone or OIDCAlgHS256.
	Alg string
	// KeyID replaces the kid of the header.
	KeyID string
	// ForeignKey signs with a key that the JWKS does not publish.
	ForeignKey bool
	// AuthorizeError makes the authorization endpoint redirect back with this error and no code.
	AuthorizeError string
	// TokenStatus and TokenError make the token endpoint fail with this status and error code.
	TokenStatus int
	TokenError  string
}

// oidcGrant is an authorization code not yet exchanged.
type oidcGrant struct {
	request url.Values
	login   OIDCLogin
}

// FakeOIDC is a fake OpenID Connect identity provider for the authorization code flow with PKCE: discovery, JWKS,
// authorization and token endpoints on a loopback address. It records what it was asked. Its issuer is URL.
type FakeOIDC struct {
	// URL is the base URL of the provider, http://127.0.0.1:<port>.
	URL string

	mu          sync.Mutex
	document    map[string]any
	unpublished bool
	requests    []string

	key, foreign           *rsa.PrivateKey
	clientID, clientSecret string
	login                  OIDCLogin
	grants                 map[string]oidcGrant
	authorizations         []url.Values
	rejections             []string
}

// NewFakeOIDC starts the provider with a complete discovery document and stops it when the test ends. Its token
// endpoint accepts no client until Client names one.
func NewFakeOIDC(t testing.TB) *FakeOIDC {
	t.Helper()
	newKey := func() *rsa.PrivateKey {
		key, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			t.Fatalf("oidc key: %v", err)
		}
		return key
	}
	f := &FakeOIDC{key: newKey(), foreign: newKey(), grants: map[string]oidcGrant{}}
	keys := jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &f.key.PublicKey, KeyID: oidcKeyID, Algorithm: string(jose.RS256), Use: "sig"}}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/openid-configuration", f.discovery)
	mux.HandleFunc("GET /jwks", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, keys) })
	mux.HandleFunc("GET /authorize", f.authorize)
	mux.HandleFunc("POST /token", f.token)
	server := httptest.NewServer(f.record(mux))
	t.Cleanup(server.Close)
	f.URL = server.URL
	f.document = map[string]any{
		"issuer": f.URL, "authorization_endpoint": f.URL + "/authorize", "token_endpoint": f.URL + "/token", "jwks_uri": f.URL + "/jwks",
		"response_types_supported": []string{"code"}, "subject_types_supported": []string{"public"},
		"id_token_signing_alg_values_supported": []string{string(jose.RS256)},
		"token_endpoint_auth_methods_supported": []string{"client_secret_basic", "client_secret_post"},
		"code_challenge_methods_supported":      []string{"S256"},
	}
	return f
}

// Client registers the credentials that the token endpoint accepts.
func (f *FakeOIDC) Client(id, secret string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.clientID, f.clientSecret = id, secret
}

// Login chooses what the authorization requests from now on get.
func (f *FakeOIDC) Login(login OIDCLogin) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.login = login
}

// Authorizations are the query parameters of the authorization requests received so far.
func (f *FakeOIDC) Authorizations() []url.Values {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.authorizations)
}

// Rejections are the reasons the token endpoint refused a request (other than a failure the test asked for).
func (f *FakeOIDC) Rejections() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.rejections)
}

func (f *FakeOIDC) authorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	redirect, err := url.Parse(q.Get("redirect_uri"))
	if err != nil || !redirect.IsAbs() {
		http.Error(w, "invalid redirect_uri", http.StatusBadRequest)
		return
	}
	f.mu.Lock()
	f.authorizations = append(f.authorizations, q)
	back := redirect.Query()
	back.Set("state", q.Get("state"))
	if f.login.AuthorizeError != "" {
		back.Set("error", f.login.AuthorizeError)
	} else {
		code := RandomToken(24)
		f.grants[code] = oidcGrant{request: q, login: f.login}
		back.Set("code", code)
	}
	f.mu.Unlock()
	redirect.RawQuery = back.Encode()
	// The fake sends the browser wherever the client under test asked, which is what the tests observe.
	http.Redirect(w, r, redirect.String(), http.StatusFound) //nolint:gosec // G710: a fake provider on loopback
}

// token exchanges a code once, for the client and the redirect_uri of its authorization request, against the verifier
// of its PKCE challenge.
func (f *FakeOIDC) token(w http.ResponseWriter, r *http.Request) {
	id, secret, basic := r.BasicAuth()
	if basic {
		// RFC 6749 2.3.1: both are form-encoded before Basic.
		id, secret = formDecode(id), formDecode(secret)
	} else {
		id, secret = r.PostFormValue("client_id"), r.PostFormValue("client_secret")
	}
	code, verifier := r.PostFormValue("code"), r.PostFormValue("code_verifier")
	challenge := sha256.Sum256([]byte(verifier))

	f.mu.Lock()
	defer f.mu.Unlock()
	grant, ok := f.grants[code]
	reason, status := "", http.StatusBadRequest
	switch {
	case f.clientID == "" || id != f.clientID || secret != f.clientSecret:
		reason, status = "invalid_client", http.StatusUnauthorized
	case r.PostFormValue("grant_type") != "authorization_code":
		reason = "unsupported_grant_type"
	case !ok:
		reason = "invalid_grant: unknown or used code"
	case r.PostFormValue("redirect_uri") != grant.request.Get("redirect_uri"):
		reason = "invalid_grant: redirect_uri differs from the authorization request"
	case grant.request.Get("code_challenge_method") != "S256" ||
		base64.RawURLEncoding.EncodeToString(challenge[:]) != grant.request.Get("code_challenge"):
		reason = "invalid_grant: code_verifier does not match the S256 challenge"
	}
	if reason != "" {
		f.rejections = append(f.rejections, reason)
		code, _, _ := strings.Cut(reason, ":")
		tokenFailure(w, status, code)
		return
	}
	delete(f.grants, code)
	if grant.login.TokenStatus != 0 {
		tokenFailure(w, grant.login.TokenStatus, grant.login.TokenError)
		return
	}
	idToken, err := f.idToken(grant)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]any{"access_token": RandomToken(24), "token_type": "Bearer", "expires_in": 3600, "id_token": idToken})
}

func formDecode(s string) string {
	decoded, err := url.QueryUnescape(s)
	if err != nil {
		return s
	}
	return decoded
}

func tokenFailure(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	// A failed write shows as a failed sign-in of the test.
	if err := json.NewEncoder(w).Encode(map[string]string{"error": code}); err != nil {
		return
	}
}

// idToken builds the compact JWS by hand: a test needs tokens that a JOSE library refuses to make.
func (f *FakeOIDC) idToken(grant oidcGrant) (string, error) {
	now := time.Now()
	claims := map[string]any{
		"iss": f.URL, "aud": grant.request.Get("client_id"), "sub": "it-subject", "nonce": grant.request.Get("nonce"),
		"iat": now.Unix(), "exp": now.Add(5 * time.Minute).Unix(), "email_verified": true,
	}
	for name, value := range grant.login.Claims {
		if value == nil {
			delete(claims, name)
			continue
		}
		claims[name] = value
	}
	header := map[string]any{"typ": "JWT", "alg": string(jose.RS256), "kid": oidcKeyID}
	if grant.login.Alg != "" {
		header["alg"] = grant.login.Alg
	}
	if grant.login.KeyID != "" {
		header["kid"] = grant.login.KeyID
	}
	var parts []string
	for _, part := range []map[string]any{header, claims} {
		data, err := json.Marshal(part)
		if err != nil {
			return "", err
		}
		parts = append(parts, base64.RawURLEncoding.EncodeToString(data))
	}
	signed := strings.Join(parts, ".")
	var signature []byte
	switch grant.login.Alg {
	case OIDCAlgNone:
	case OIDCAlgHS256:
		mac := hmac.New(sha256.New, []byte(f.clientSecret))
		mac.Write([]byte(signed))
		signature = mac.Sum(nil)
	default:
		key := f.key
		if grant.login.ForeignKey {
			key = f.foreign
		}
		digest := sha256.Sum256([]byte(signed))
		var err error
		if signature, err = rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:]); err != nil {
			return "", err
		}
	}
	return signed + "." + base64.RawURLEncoding.EncodeToString(signature), nil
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
		// The body is recorded and given back to the handler (the token endpoint reads it).
		body, _ := io.ReadAll(r.Body)
		seen.Write(body)
		r.Body = io.NopCloser(bytes.NewReader(body))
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
