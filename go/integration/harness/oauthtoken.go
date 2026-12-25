package harness

import (
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"net/url"
	"testing"
)

// oauthCallback is the loopback redirect address of the client OAuthAccessToken registers.
const oauthCallback = "http://127.0.0.1:9/callback"

// OAuthAccessToken connects a new public client as the user of the session cookie, who must belong to one organization,
// and returns its access token for the MCP server: registration, authorization with PKCE, consent and code exchange.
func OAuthAccessToken(t testing.TB, s *Server, cookie string) string {
	t.Helper()
	client := Decode[struct {
		ID string `json:"client_id"`
	}](t, API(t, s, Anonymous, http.MethodPost, "/api/auth/oauth2/register", map[string]any{
		"client_name": "it-" + RandomToken(8), "redirect_uris": []string{oauthCallback}, "token_endpoint_auth_method": "none",
	}).RequireStatus(t, http.StatusCreated)).ID

	verifier := RandomToken(32)
	sum := sha256.Sum256([]byte(verifier))
	resource := s.BaseURL + MCPPath
	query := url.Values{
		"response_type": {"code"}, "client_id": {client}, "redirect_uri": {oauthCallback}, "state": {"it"},
		"scope": {"mcp"}, "resource": {resource},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])}, "code_challenge_method": {"S256"},
	}
	callback := ApproveAuthorization(t, s, cookie, s.BaseURL+"/api/auth/oauth2/authorize?"+query.Encode())
	code := callback.Query().Get("code")

	form := url.Values{
		"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {oauthCallback}, "client_id": {client},
		"code_verifier": {verifier}, "resource": {resource},
	}
	exchanged := Raw(t, s, http.MethodPost, "/api/auth/oauth2/token",
		map[string]string{"Content-Type": "application/x-www-form-urlencoded"}, []byte(form.Encode()))
	return Decode[struct {
		AccessToken string `json:"access_token"`
	}](t, exchanged.RequireStatus(t, http.StatusOK)).AccessToken
}

// ApproveAuthorization opens the authorization address as the browser of the user of the session cookie, who must
// belong to one organization, accepts the consent and returns the address the browser is sent back to.
func ApproveAuthorization(t testing.TB, s *Server, cookie, authorize string) *url.URL {
	t.Helper()
	return answerConsent(t, s, cookie, authorize, true)
}

// DenyAuthorization is ApproveAuthorization for a user who refuses the consent.
func DenyAuthorization(t testing.TB, s *Server, cookie, authorize string) *url.URL {
	t.Helper()
	return answerConsent(t, s, cookie, authorize, false)
}

func answerConsent(t testing.TB, s *Server, cookie, authorize string, accept bool) *url.URL {
	t.Helper()
	authorized := GetNoFollow(t, authorize, map[string]string{"Cookie": cookie})
	consentPage := authorized.Header.Get("Location")
	if authorized.Status != http.StatusFound {
		consentPage = redirectAnswer(t, authorized)
	}
	answered := API(t, s, Credential{Cookie: cookie}, http.MethodPost, "/api/auth/oauth2/consent",
		map[string]any{"accept": accept, "oauth_query": parseAddress(t, consentPage).RawQuery}).RequireStatus(t, http.StatusOK)
	return parseAddress(t, redirectAnswer(t, answered))
}

// redirectAnswer is the address of an answer that sends the browser somewhere as JSON.
func redirectAnswer(t testing.TB, r Resp) string {
	t.Helper()
	return Decode[struct {
		URL string `json:"url"`
	}](t, r).URL
}

func parseAddress(t testing.TB, address string) *url.URL {
	t.Helper()
	u, err := url.Parse(address)
	if err != nil {
		t.Fatalf("not an address: %q: %v", address, err)
	}
	return u
}
