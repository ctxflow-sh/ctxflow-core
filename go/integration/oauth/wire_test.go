//go:build integration

package oauth

import (
	"cmp"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// redirectURI is the loopback redirect address the clients of the tests register.
const redirectURI = "http://127.0.0.1:8123/callback"

// toolCount is the number of tools of the MCP server (the operations of the API that carry x-mcp-expose).
const toolCount = 29

func (o *oauthSuite) mcpResource() string { return o.s.BaseURL + harness.MCPPath }

// tokenSet is the answer of the token endpoint.
type tokenSet struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int    `json:"expires_in"`
	TokenType    string `json:"token_type"`
	Scope        string `json:"scope"`
}

// oauthError is the error body of the OAuth endpoints (RFC 6749 5.2).
type oauthError struct {
	Error string `json:"error"`
}

// assertOAuthError requires the status and the `error` of an OAuth endpoint answer.
func assertOAuthError(t *testing.T, r harness.Resp, status int, want string) {
	t.Helper()
	r.RequireStatus(t, status)
	harness.Equal(t, "error", harness.Decode[oauthError](t, r).Error, want)
}

// fresh are the headers of a call to /api/auth/oauth2/*, and of the other auth routes: a client address nobody used
// before, so that the per-address rate limit of the auth routes (429) never decides a test.
func fresh(extra map[string]string) map[string]string {
	h := harness.FromNewClient(clientPrefix)
	for k, v := range extra {
		h[k] = v
	}
	return h
}

// postJSON POSTs a JSON body to an OAuth route of s from a fresh address.
func postJSON(t *testing.T, s *harness.Server, path string, extra map[string]string, body any) harness.Resp {
	t.Helper()
	extra["Content-Type"] = "application/json"
	return harness.Raw(t, s, http.MethodPost, path, fresh(extra), []byte(harness.JSON(t, body)))
}

// postForm POSTs a form to an OAuth route of s from a fresh address.
func (o *oauthSuite) postForm(t *testing.T, path string, form map[string]string) harness.Resp {
	t.Helper()
	values := url.Values{}
	for k, v := range form {
		values.Set(k, v)
	}
	headers := fresh(map[string]string{"Content-Type": "application/x-www-form-urlencoded"})
	return harness.Raw(t, o.s, http.MethodPost, path, headers, []byte(values.Encode()))
}

// register calls the registration endpoint of s.
func register(t *testing.T, s *harness.Server, body map[string]any) harness.Resp {
	t.Helper()
	return postJSON(t, s, "/api/auth/oauth2/register", map[string]string{}, body)
}

// registerClient registers a public client through the registration endpoint (RFC 7591) and returns its id. With no
// redirect address it registers redirectURI.
func (o *oauthSuite) registerClient(t *testing.T, name string, redirectURIs ...string) string {
	t.Helper()
	if len(redirectURIs) == 0 {
		redirectURIs = []string{redirectURI}
	}
	r := register(t, o.s, map[string]any{
		"client_name": name, "redirect_uris": redirectURIs, "token_endpoint_auth_method": "none",
		"grant_types": []string{"authorization_code", "refresh_token"}, "response_types": []string{"code"},
		"scope": "mcp offline_access",
	}).RequireStatus(t, http.StatusCreated)
	return harness.Decode[struct {
		ClientID string `json:"client_id"`
	}](t, r).ClientID
}

// pkce is a code verifier and its S256 challenge.
type pkce struct{ verifier, challenge string }

func newPKCE() pkce {
	verifier := harness.RandomToken(32)
	sum := sha256.Sum256([]byte(verifier))
	return pkce{verifier: verifier, challenge: base64.RawURLEncoding.EncodeToString(sum[:])}
}

// authorizeParams are the query of an authorize request; the zero value of a field is its default.
type authorizeParams struct {
	clientID string
	// redirectURI defaults to redirectURI, scope to "mcp offline_access", resource to the MCP server.
	redirectURI, scope, resource string
	// challenge defaults to a new one.
	challenge string
	// noChallenge and noResource leave the parameter out.
	noChallenge, noResource bool
}

// authorizeLocation is the address GET /oauth2/authorize sends the browser to (a 302, or the same address as JSON).
func (o *oauthSuite) authorizeLocation(t *testing.T, p authorizeParams, cookie string) *url.URL {
	t.Helper()
	query := url.Values{
		"response_type": {"code"}, "client_id": {p.clientID}, "redirect_uri": {cmp.Or(p.redirectURI, redirectURI)},
		"scope": {cmp.Or(p.scope, "mcp offline_access")}, "state": {"s-1"},
	}
	if !p.noChallenge {
		query.Set("code_challenge", cmp.Or(p.challenge, newPKCE().challenge))
		query.Set("code_challenge_method", "S256")
	}
	if !p.noResource {
		query.Set("resource", cmp.Or(p.resource, o.mcpResource()))
	}
	r := o.getAuthorize(t, query, cookie)
	location := r.Header.Get("Location")
	if r.Status != http.StatusFound {
		location = harness.Decode[struct {
			URL string `json:"url"`
		}](t, r).URL
	}
	return o.resolve(t, location)
}

// getAuthorize GETs the authorize endpoint without following the redirect.
func (o *oauthSuite) getAuthorize(t *testing.T, query url.Values, cookie string) harness.Resp {
	t.Helper()
	headers := fresh(nil)
	if cookie != "" {
		headers["Cookie"] = cookie
	}
	return harness.GetNoFollow(t, o.s.BaseURL+"/api/auth/oauth2/authorize?"+query.Encode(), headers)
}

// resolve parses an address the server gave, relative to its base URL.
func (o *oauthSuite) resolve(t *testing.T, location string) *url.URL {
	t.Helper()
	base, err := url.Parse(o.s.BaseURL)
	if err != nil {
		t.Fatalf("base URL: %v", err)
	}
	u, err := base.Parse(location)
	if err != nil {
		t.Fatalf("not an address: %q: %v", location, err)
	}
	return u
}

// consentPost answers the consent page of the user of cookie.
func (o *oauthSuite) consentPost(t *testing.T, cookie string, body map[string]any) harness.Resp {
	t.Helper()
	return postJSON(t, o.s, "/api/auth/oauth2/consent", map[string]string{"Cookie": cookie, "Origin": o.s.BaseURL}, body)
}

// redirectOf is the address a consent or continue answer sends the browser to.
func (o *oauthSuite) redirectOf(t *testing.T, r harness.Resp) *url.URL {
	t.Helper()
	return o.resolve(t, harness.Decode[struct {
		URL string `json:"url"`
	}](t, r).URL)
}

// granted is an authorization code before it is exchanged.
type granted struct {
	clientID, code, verifier, redirectURI string
}

// hasSeveralOrganizations reports whether the user of the session cookie belongs to more than one organization.
func hasSeveralOrganizations(t *testing.T, cookie string) bool {
	t.Helper()
	_, value, _ := strings.Cut(cookie, "=")
	signed, err := url.QueryUnescape(value)
	if err != nil {
		t.Fatalf("session cookie %q: %v", cookie, err)
	}
	token, _, _ := strings.Cut(signed, ".")
	return harness.One[int](t, `select count(*)::int from member where user_id = (select user_id from session where token = $1)`, token) > 1
}

// grantCode is authorize plus approve: it returns the authorization code, before it is exchanged. A user with several
// organizations first goes through the organization choice: POST /oauth2/continue with the query of the consent page,
// then the consent with the query it returns. The organization is the active organization of the session.
func (o *oauthSuite) grantCode(t *testing.T, clientID, cookie, redirect string) granted {
	t.Helper()
	p := newPKCE()
	location := o.authorizeLocation(t, authorizeParams{clientID: clientID, challenge: p.challenge, redirectURI: redirect}, cookie)
	redirected, query := location, location.RawQuery
	if location.Path == "/oauth/consent" {
		if hasSeveralOrganizations(t, cookie) {
			chosen := postJSON(t, o.s, "/api/auth/oauth2/continue", map[string]string{"Cookie": cookie, "Origin": o.s.BaseURL},
				map[string]any{"postLogin": true, "oauth_query": query}).RequireStatus(t, http.StatusOK)
			next := o.redirectOf(t, chosen)
			harness.Equal(t, "continue goes to", next.Path, "/oauth/consent")
			query = next.RawQuery
		}
		redirected = o.redirectOf(t, o.consentPost(t, cookie, map[string]any{"accept": true, "oauth_query": query}).RequireStatus(t, http.StatusOK))
	}
	code := redirected.Query().Get("code")
	if code == "" {
		t.Fatalf("no authorization code in %s", redirected)
	}
	return granted{clientID: clientID, code: code, verifier: p.verifier, redirectURI: redirect}
}

func (o *oauthSuite) tokenRequest(t *testing.T, form map[string]string) harness.Resp {
	t.Helper()
	return o.postForm(t, "/api/auth/oauth2/token", form)
}

// exchange trades the code for tokens; over replaces form fields.
func (o *oauthSuite) exchange(t *testing.T, g granted, over map[string]string) harness.Resp {
	t.Helper()
	form := map[string]string{
		"grant_type": "authorization_code", "code": g.code, "redirect_uri": g.redirectURI, "client_id": g.clientID,
		"code_verifier": g.verifier, "resource": o.mcpResource(),
	}
	for k, v := range over {
		form[k] = v
	}
	return o.tokenRequest(t, form)
}

// connect is the whole authorization code flow of a user: authorize, approve, exchange. With no redirect address it
// uses redirectURI.
func (o *oauthSuite) connect(t *testing.T, clientID, cookie string, redirect ...string) tokenSet {
	t.Helper()
	g := o.grantCode(t, clientID, cookie, cmp.Or(append(redirect, redirectURI)...))
	return harness.Decode[tokenSet](t, o.exchange(t, g, nil).RequireStatus(t, http.StatusOK))
}

func (o *oauthSuite) refreshGrant(t *testing.T, clientID, refreshToken string, extra map[string]string) harness.Resp {
	t.Helper()
	form := map[string]string{"grant_type": "refresh_token", "refresh_token": refreshToken, "client_id": clientID}
	for k, v := range extra {
		form[k] = v
	}
	return o.tokenRequest(t, form)
}

// mcp calls tools/list on the MCP endpoint with the token and returns the HTTP answer.
func (o *oauthSuite) mcp(t *testing.T, token string) harness.Resp {
	t.Helper()
	return harness.MCP(t, o.s, token, "tools/list", map[string]any{})
}

// toolNames lists the tools the MCP server offers to the token.
func (o *oauthSuite) toolNames(t *testing.T, token string) []string {
	t.Helper()
	tools := harness.MCPResult[struct{ Tools []struct{ Name string } }](t, o.mcp(t, token)).Tools
	names := make([]string, len(tools))
	for i, tool := range tools {
		names[i] = tool.Name
	}
	return names
}

// projectsOf lists the ids of the projects listProjects returns to this OAuth token.
func (o *oauthSuite) projectsOf(t *testing.T, token string) []string {
	t.Helper()
	projects := harness.ToolJSON[[]struct{ ID string }](t, harness.CallTool(t, o.s, token, "listProjects", map[string]any{}))
	ids := make([]string, len(projects))
	for i, p := range projects {
		ids[i] = p.ID
	}
	return ids
}

// expectRestRefuses requires that the REST API refuses an OAuth token: 401 invalid_token, and no pointer to OAuth.
func (o *oauthSuite) expectRestRefuses(t *testing.T, token string) {
	t.Helper()
	r := harness.Get(t, o.s, harness.Bearer(token), harness.ProjectsPath)
	harness.Equal(t, "status", r.Status, http.StatusUnauthorized)
	harness.Equal(t, "WWW-Authenticate", r.Header.Get("WWW-Authenticate"), `Bearer error="invalid_token"`)
}

// jwt is a decoded access token.
type jwt struct {
	header, payload map[string]any
}

func decodeJWT(t *testing.T, token string) jwt {
	t.Helper()
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatalf("not a JWT: %q", token)
	}
	var out [2]map[string]any
	for i, part := range parts[:2] {
		data, err := base64.RawURLEncoding.DecodeString(part)
		if err != nil || json.Unmarshal(data, &out[i]) != nil {
			t.Fatalf("JWT part %d is not base64url JSON: %q", i, part)
		}
	}
	return jwt{header: out[0], payload: out[1]}
}

// publishCIMD publishes the metadata document of a CIMD client at the test seam of the server.
func (o *oauthSuite) publishCIMD(t *testing.T, clientID string, redirectURIs []string) {
	t.Helper()
	body := map[string]any{"clientId": clientID, "document": map[string]any{
		"client_id": clientID, "client_name": "CIMD app", "redirect_uris": redirectURIs, "token_endpoint_auth_method": "none",
		"grant_types": []string{"authorization_code", "refresh_token"}, "response_types": []string{"code"},
	}}
	r := harness.Raw(t, o.s, http.MethodPost, "/api/_test/cimd-document",
		map[string]string{"Content-Type": "application/json", "Origin": o.s.BaseURL}, []byte(harness.JSON(t, body)))
	r.RequireStatus(t, http.StatusOK)
}

// newName is a client name nobody used before, with a prefix the tests filter the connected apps by.
func newName(prefix string) string { return prefix + "-" + uuid.NewString() }
