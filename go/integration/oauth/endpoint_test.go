//go:build integration

package oauth

import (
	"encoding/base64"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

func (o *oauthSuite) endpoint(t *testing.T) {
	t.Run("answers a request with no token with 401 and the metadata of the resource", o.noTokenMetadata)
	t.Run("serves the well-known documents at the root with the same JSON as the suffixed ones", o.rootDocuments)
	t.Run("forbids framing the consent page", func(t *testing.T) {
		r := harness.Raw(t, o.s, http.MethodGet, "/oauth/consent", nil, nil).RequireStatus(t, http.StatusOK)
		harness.Equal(t, "X-Frame-Options", r.Header.Get("X-Frame-Options"), "DENY")
		harness.Equal(t, "Content-Security-Policy", r.Header.Get("Content-Security-Policy"), "frame-ancestors 'none'")
	})
	t.Run("serves the 51 tools of the server to a token, and the REST API refuses that token", o.toolsAndRest)
	t.Run("completes the flow of a client that sends no resource: the token is for the MCP server", o.noResource)
	t.Run("stops a token and its refresh token when the consent is revoked (test seam route)", o.seamRevoke)
	t.Run("answers 403 once the user is no longer a member of the organization", o.removedMember)
	t.Run("ends the grants of a user who leaves or is removed from the organization: 401 on the MCP endpoint, refresh refused, no grant left", o.leaveAndRemove)
	t.Run("refuses a token that was issued for another resource", o.otherAudience)
	t.Run("lets a client registered with the CLI complete the flow, and stops it when the CLI disables it", o.cliClient)
	t.Run("answers 401, never 500, to a bearer that looks like a JWT and is not one", o.garbageBearer)
}

func (o *oauthSuite) noTokenMetadata(t *testing.T) {
	r := harness.MCP(t, o.s, "", "tools/list", map[string]any{})
	harness.Equal(t, "status", r.Status, http.StatusUnauthorized)
	o.assertMCPChallenge(t, r)
	o.assertResourceDocument(t, harness.MCPPath, o.mcpResource(), "mcp")
	doc := harness.Raw(t, o.s, http.MethodGet, authServerDocument+"/api/auth", nil, nil).RequireStatus(t, http.StatusOK).Map(t)
	for _, key := range []string{"introspection_endpoint", "userinfo_endpoint", "end_session_endpoint"} {
		if _, ok := doc[key]; ok {
			t.Errorf("the authorization server metadata advertises %s", key)
		}
	}
	harness.Equal(t, "registration_endpoint", doc["registration_endpoint"], any(o.s.BaseURL+"/api/auth/oauth2/register"))
}

func (o *oauthSuite) rootDocuments(t *testing.T) {
	documents := []struct{ root, suffixed string }{
		{resourceDocument, resourceDocument + harness.MCPPath},
		{authServerDocument, authServerDocument + "/api/auth"},
	}
	for _, d := range documents {
		root := harness.Raw(t, o.s, http.MethodGet, d.root, nil, nil).RequireStatus(t, http.StatusOK)
		if !strings.Contains(root.Header.Get("Content-Type"), "application/json") {
			t.Errorf("%s: Content-Type %q", d.root, root.Header.Get("Content-Type"))
		}
		suffixed := harness.Raw(t, o.s, http.MethodGet, d.suffixed, nil, nil)
		harness.Equal(t, d.root, root.Map(t), suffixed.Map(t))
	}
}

func (o *oauthSuite) toolsAndRest(t *testing.T) {
	clientID := o.registerClient(t, newName("mcp-tools"))
	tokens := o.connect(t, clientID, o.w.A.Cookies[harness.RoleMember])
	harness.Equal(t, "tools", len(harness.ListTools(t, o.s, tokens.AccessToken)), toolCount)
	o.expectRestRefuses(t, tokens.AccessToken)
	// The REST API is a protected resource of its own, with its own scope; a registered client is linked to the MCP
	// server only.
	o.assertResourceDocument(t, "/api/v1", o.apiResource(), "api")
	harness.Equal(t, "registered resources", harness.One[int](t,
		`select count(*)::int from oauth_client_resource where client_id = $1 and resource_id like $2`, clientID, o.s.BaseURL+"%"), 1)
}

// assertMCPChallenge requires that the answer of the MCP endpoint points to the metadata of the MCP resource.
func (o *oauthSuite) assertMCPChallenge(t *testing.T, r harness.Resp) {
	t.Helper()
	want := `resource_metadata="` + o.s.BaseURL + `/.well-known/oauth-protected-resource/api/v1/mcp"`
	if challenge := r.Header.Get("WWW-Authenticate"); !strings.Contains(challenge, want) {
		t.Errorf("WWW-Authenticate %q lacks %s", challenge, want)
	}
}

// assertResourceDocument requires the protected resource metadata (RFC 9728) served for the path of a resource.
func (o *oauthSuite) assertResourceDocument(t *testing.T, path, resource, scope string) {
	t.Helper()
	r := harness.Raw(t, o.s, http.MethodGet, resourceDocument+path, nil, nil).RequireStatus(t, http.StatusOK)
	harness.Equal(t, "resource metadata", r.Map(t), map[string]any{
		"resource": resource, "authorization_servers": []any{o.s.BaseURL + "/api/auth"},
		"scopes_supported": []any{scope}, "bearer_methods_supported": []any{"header"},
	})
}

// tokenFor runs the flow with the given authorize parameters and token form fields and returns the token answer.
func (o *oauthSuite) tokenFor(t *testing.T, p authorizeParams, cookie string, over map[string]string) harness.Resp {
	t.Helper()
	pk := newPKCE()
	p.challenge = pk.challenge
	location := o.authorizeLocation(t, p, cookie)
	consent := o.consentPost(t, cookie, map[string]any{"accept": true, "oauth_query": location.RawQuery})
	code := o.redirectOf(t, consent).Query().Get("code")
	form := map[string]string{
		"grant_type": "authorization_code", "code": code, "redirect_uri": redirectURI, "client_id": p.clientID, "code_verifier": pk.verifier,
	}
	maps.Copy(form, over)
	return o.tokenRequest(t, form)
}

func (o *oauthSuite) noResource(t *testing.T) {
	clientID := o.registerClient(t, newName("mcp-noresource"))
	r := o.tokenFor(t, authorizeParams{clientID: clientID, noResource: true}, o.w.B.Cookies[harness.RoleMember], nil)
	token := harness.Decode[tokenSet](t, r.RequireStatus(t, http.StatusOK)).AccessToken
	harness.Equal(t, "JWT parts", len(strings.Split(token, ".")), 3)
	harness.Equal(t, "aud", decodeJWT(t, token).payload["aud"], any(o.mcpResource()))
	harness.Equal(t, "tools", len(harness.ListTools(t, o.s, token)), toolCount)
}

func (o *oauthSuite) seamRevoke(t *testing.T) {
	clientID := o.registerClient(t, newName("mcp-seam"))
	userID := o.w.B.UserIDs[harness.RoleViewer]
	tokens := o.connect(t, clientID, o.w.B.Cookies[harness.RoleViewer])
	harness.Equal(t, "tools", len(harness.ListTools(t, o.s, tokens.AccessToken)), toolCount)
	consent := harness.First(t, consentRows(t, userID, clientID), "consent")
	body := harness.JSON(t, map[string]any{"userId": userID, "consentId": consent.ID})
	harness.Raw(t, o.s, http.MethodPost, "/api/_test/revoke-consent",
		map[string]string{"Content-Type": "application/json", "Origin": o.s.BaseURL}, []byte(body)).RequireStatus(t, http.StatusOK)
	harness.Equal(t, "consents", len(consentRows(t, userID, clientID)), 0)
	harness.Equal(t, "refresh tokens", len(refreshRows(t, userID, clientID)), 0)
	harness.Equal(t, "access token", o.mcp(t, tokens.AccessToken).Status, http.StatusUnauthorized)
	harness.Equal(t, "refresh token", o.refreshGrant(t, clientID, tokens.RefreshToken).Status, http.StatusBadRequest)
}

func (o *oauthSuite) removedMember(t *testing.T) {
	tenant := harness.SeedTenant(t, "oauth-removed")
	member := harness.SeedMember(t, tenant, harness.MemberOpts{Role: harness.RoleOwner, Email: "it-" + uuid.NewString() + "@example.test"})
	// A second owner, so the last-owner guard lets the first member go.
	harness.SeedSession(t, tenant)
	clientID := o.registerClient(t, newName("mcp-removed"))
	token := o.connect(t, clientID, member.Cookie).AccessToken
	harness.Equal(t, "tools", len(harness.ListTools(t, o.s, token)), toolCount)
	harness.Exec(t, `delete from member where organization_id = $1 and user_id = $2`, tenant.TenantID, member.UserID)
	harness.Equal(t, "after removal", o.mcp(t, token).Status, http.StatusForbidden)
}

func (o *oauthSuite) leaveAndRemove(t *testing.T) {
	tenant := harness.SeedTenant(t, "oauth-left")
	leaver := harness.SeedMember(t, tenant, harness.MemberOpts{Role: harness.RoleOwner, Email: "it-" + uuid.NewString() + "@example.test"})
	// A second owner, so the last-owner guard lets the first member leave; it also removes the third.
	owner := harness.SeedSession(t, tenant)
	removed := harness.SeedMember(t, tenant, harness.MemberOpts{Role: harness.RoleMember, Email: "it-" + uuid.NewString() + "@example.test"})
	clientID := o.registerClient(t, newName("mcp-left"))
	grantsOf := func(userID string) int {
		return harness.One[int](t, `select count(*)::int from oauth_consent where reference_id = $1 and user_id = $2`, tenant.TenantID, userID)
	}
	leaverTokens := o.connect(t, clientID, leaver.Cookie)
	removedTokens := o.connect(t, clientID, removed.Cookie)
	harness.Equal(t, "grants of the leaver", grantsOf(leaver.UserID), 1)
	harness.Equal(t, "grants of the removed", grantsOf(removed.UserID), 1)

	harness.API(t, o.s, harness.Credential{Cookie: leaver.Cookie}, http.MethodPost, "/api/v1/auth/organization/leave",
		map[string]any{"organizationId": tenant.TenantID}).RequireStatus(t, http.StatusOK)
	harness.API(t, o.s, harness.Credential{Cookie: owner}, http.MethodPost, "/api/v1/auth/organization/remove-member",
		map[string]any{"organizationId": tenant.TenantID, "memberIdOrEmail": removed.Email}).RequireStatus(t, http.StatusOK)

	for _, c := range []struct {
		name   string
		tokens tokenSet
		userID string
	}{{"leaver", leaverTokens, leaver.UserID}, {"removed", removedTokens, removed.UserID}} {
		harness.Equal(t, c.name+" access token", o.mcp(t, c.tokens.AccessToken).Status, http.StatusUnauthorized)
		harness.Equal(t, c.name+" refresh token", o.refreshGrant(t, clientID, c.tokens.RefreshToken).Status, http.StatusBadRequest)
		harness.Equal(t, c.name+" grants", grantsOf(c.userID), 0)
	}
}

func (o *oauthSuite) otherAudience(t *testing.T) {
	clientID := o.registerClient(t, newName("mcp-audience"))
	other := "https://other.example.com/api"
	// A second protected resource: the server registers no other, so the row is seeded.
	harness.Exec(t, `insert into oauth_resource (id, identifier, name, created_at, updated_at) values ($1, $2, 'other', now(), now()) on conflict do nothing`,
		uuid.NewString(), other)
	harness.Exec(t, `insert into oauth_client_resource (id, client_id, resource_id, created_at) values ($1, $2, $3, now())`, uuid.NewString(), clientID, other)
	r := o.tokenFor(t, authorizeParams{clientID: clientID, resource: other}, o.w.B.Cookies[harness.RoleAdmin], map[string]string{"resource": other})
	token := harness.Decode[tokenSet](t, r.RequireStatus(t, http.StatusOK)).AccessToken
	// Valid and signed by this server, but not addressed to the MCP server.
	harness.Equal(t, "status", o.mcp(t, token).Status, http.StatusUnauthorized)
}

// registeredClientID is the client_id the `oauth-client add` command printed.
var registeredClientID = regexp.MustCompile(`client_id\s+(\S+)`)

func (o *oauthSuite) cliClient(t *testing.T) {
	cookie := o.w.B.Cookies[harness.RoleMember]
	added := o.s.OAuthClient(t, "add", "--name", "Registered by hand", "--redirect-uri", "http://127.0.0.1/callback")
	match := registeredClientID.FindStringSubmatch(added)
	if match == nil {
		t.Fatalf("no client_id in the output of oauth-client add: %s", added)
	}
	clientID := match[1]
	if listed, want := o.s.OAuthClient(t, "list"), clientID+"\tcli\tactive\tRegistered by hand"; !strings.Contains(listed, want) {
		t.Errorf("oauth-client list lacks %q:\n%s", want, listed)
	}
	// Loopback redirects match on any port (RFC 8252).
	token := o.connect(t, clientID, cookie, "http://127.0.0.1:51789/callback").AccessToken
	harness.Equal(t, "tools", len(harness.ListTools(t, o.s, token)), toolCount)

	o.s.OAuthClient(t, "disable", clientID)
	r := o.getAuthorize(t, url.Values{"response_type": {"code"}, "client_id": {clientID}, "redirect_uri": {redirectURI}}, cookie)
	if refusal := refusalOf(r); !strings.Contains(refusal, "client_disabled") {
		t.Errorf("a disabled client is not refused as client_disabled: %s", refusal)
	}
	// The token of a disabled client stops at once.
	harness.Equal(t, "access token", o.mcp(t, token).Status, http.StatusUnauthorized)
}

// refusalOf is where an authorize refusal is written: the Location header, or the body.
func refusalOf(r harness.Resp) string {
	if location := r.Header.Get("Location"); location != "" {
		return location
	}
	return string(r.Body)
}

func (o *oauthSuite) garbageBearer(t *testing.T) {
	b64 := func(value string) string { return base64.RawURLEncoding.EncodeToString([]byte(value)) }
	garbage := []string{
		"aaa.bbb.ccc",
		"eyJ.e30.x",
		b64("not json") + "." + b64("{}") + "." + b64("sig"),
		b64(`{"alg":"none"}`) + "." + b64("{}") + ".",
		b64(`{"alg":"HS256","typ":"at+jwt","kid":"x"}`) + "." + b64(`{"sub":"u"}`) + "." + b64("sig"),
		b64(`{"alg":"EdDSA","typ":"at+jwt"}`) + ".e30." + b64("sig"),
		"a.b.c.d",
		"....",
	}
	for _, token := range garbage {
		harness.Equal(t, "MCP "+token, o.mcp(t, token).Status, http.StatusUnauthorized)
		harness.Equal(t, "REST "+token, harness.Get(t, o.s, harness.Bearer(token), harness.ProjectsPath).Status, http.StatusUnauthorized)
	}
}
