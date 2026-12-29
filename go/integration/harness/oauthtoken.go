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
// and returns its access token for the MCP server (see ConnectOAuthClient).
func OAuthAccessToken(t testing.TB, s *Server, cookie string) string {
	t.Helper()
	return ConnectOAuthClient(t, s, cookie, "mcp").AccessToken
}

// OAuthAuthorization is the authorization a new public client asks for, before the user answers it.
type OAuthAuthorization struct {
	ClientID string
	// URL is the authorize address the browser of the user opens.
	URL      string
	verifier string
}

// NewOAuthAuthorization registers a new public client and returns its authorization request, with PKCE, for scope on
// the MCP server.
func NewOAuthAuthorization(t testing.TB, s *Server, scope string) OAuthAuthorization {
	t.Helper()
	client := Decode[struct {
		ID string `json:"client_id"`
	}](t, API(t, s, Anonymous, http.MethodPost, "/api/auth/oauth2/register", map[string]any{
		"client_name": "it-" + RandomToken(8), "redirect_uris": []string{oauthCallback}, "token_endpoint_auth_method": "none",
		"grant_types": []string{"authorization_code", "refresh_token"}, "response_types": []string{"code"}, "scope": scope,
	}).RequireStatus(t, http.StatusCreated)).ID

	verifier := RandomToken(32)
	sum := sha256.Sum256([]byte(verifier))
	query := url.Values{
		"response_type": {"code"}, "client_id": {client}, "redirect_uri": {oauthCallback}, "state": {"it"},
		"scope": {scope}, "resource": {s.BaseURL + MCPPath},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])}, "code_challenge_method": {"S256"},
	}
	return OAuthAuthorization{ClientID: client, URL: s.BaseURL + "/api/auth/oauth2/authorize?" + query.Encode(), verifier: verifier}
}

// OAuthGrant is what a connected client holds.
type OAuthGrant struct {
	ClientID     string
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
}

// ConnectOAuthClient connects a new public client as the user of the session cookie, who must belong to one
// organization: registration, authorization with PKCE, consent and code exchange. The scope offline_access also gives a
// refresh token.
func ConnectOAuthClient(t testing.TB, s *Server, cookie, scope string) OAuthGrant {
	t.Helper()
	request := NewOAuthAuthorization(t, s, scope)
	code := ApproveAuthorization(t, s, cookie, request.URL).Query().Get("code")
	exchanged := oauthTokenRequest(t, s, url.Values{
		"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {oauthCallback}, "client_id": {request.ClientID},
		"code_verifier": {request.verifier}, "resource": {s.BaseURL + MCPPath},
	})
	grant := Decode[OAuthGrant](t, exchanged.RequireStatus(t, http.StatusOK))
	grant.ClientID = request.ClientID
	return grant
}

// OAuthRefresh uses the refresh token of a client and returns the answer of the token endpoint.
func OAuthRefresh(t testing.TB, s *Server, grant OAuthGrant) Resp {
	t.Helper()
	return oauthTokenRequest(t, s, url.Values{
		"grant_type": {"refresh_token"}, "refresh_token": {grant.RefreshToken}, "client_id": {grant.ClientID},
	})
}

func oauthTokenRequest(t testing.TB, s *Server, form url.Values) Resp {
	t.Helper()
	return Raw(t, s, http.MethodPost, "/api/auth/oauth2/token",
		map[string]string{"Content-Type": "application/x-www-form-urlencoded"}, []byte(form.Encode()))
}

// ConsentPage is the address the authorize request sends the browser of the user of cookie to.
func ConsentPage(t testing.TB, cookie, authorize string) *url.URL {
	t.Helper()
	authorized := GetNoFollow(t, authorize, map[string]string{"Cookie": cookie})
	page := authorized.Header.Get("Location")
	if authorized.Status != http.StatusFound {
		page = redirectAnswer(t, authorized)
	}
	return parseAddress(t, page)
}

// AnswerConsent sends the answer of the user of cookie to the consent page.
func AnswerConsent(t testing.TB, s *Server, cookie string, page *url.URL, accept bool) Resp {
	t.Helper()
	return API(t, s, Credential{Cookie: cookie}, http.MethodPost, "/api/auth/oauth2/consent",
		map[string]any{"accept": accept, "oauth_query": page.RawQuery})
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
	answered := AnswerConsent(t, s, cookie, ConsentPage(t, cookie, authorize), accept).RequireStatus(t, http.StatusOK)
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
