//go:build integration

package oauth

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

const (
	// builtinClientID is the public client the server ships for the command line; it is the only one with scope api.
	builtinClientID = "ctxflow-cli"
	// builtinRedirect is a loopback address on a port of its own: the built-in client may listen on any.
	builtinRedirect = "http://127.0.0.1:51789/callback"
	// serviceKeysPath is an internal operation guarded by a permission.
	serviceKeysPath = "/api/v1/organization/service-keys"
)

func (o *oauthSuite) restAPI(t *testing.T) {
	t.Run("the built-in client gets a token that reads and writes as the user and tells who it is, and internal operations refuse it",
		o.apiFlow)
	t.Run("a token for the MCP server does not open the REST API, and a token for the REST API does not open the MCP server",
		o.apiAndMCPTokens)
	t.Run("no dynamically registered client obtains scope api", o.apiNotForRegistered)
	t.Run("no metadata document client obtains scope api", o.apiNotForDocument)
	t.Run("revoking the consent cuts the access at the next request and refuses the refresh, and approving again revives nothing",
		o.apiRevoked)
	t.Run("every new authorization of the built-in client shows the consent page again", o.apiAlwaysAsks)
}

// builtinParams is the authorize request of the built-in client.
func (o *oauthSuite) builtinParams() authorizeParams {
	return authorizeParams{clientID: builtinClientID, redirectURI: builtinRedirect, scope: "api offline_access", resource: o.apiResource()}
}

// connectAPI is the whole authorization code flow of the built-in client for the user of cookie.
func (o *oauthSuite) connectAPI(t *testing.T, cookie string) tokenSet {
	t.Helper()
	g := o.grantFor(t, o.builtinParams(), cookie)
	return harness.Decode[tokenSet](t, o.exchange(t, g, nil).RequireStatus(t, http.StatusOK))
}

// apiProjects lists the projects a token reads on the REST API.
func (o *oauthSuite) apiProjects(t *testing.T, token string) []string {
	t.Helper()
	return harness.ListedProjectIDs(t, harness.Get(t, o.s, harness.Bearer(token), harness.ProjectsPath))
}

// linkedResources lists the protected resources a client may ask tokens for.
func linkedResources(t *testing.T, clientID string) []string {
	t.Helper()
	// resource_id holds the identifier of the resource.
	return harness.Rows[string](t, `select resource_id from oauth_client_resource where client_id = $1 order by resource_id`, clientID)
}

// assertLinkedToTheAPIOnly requires that the built-in client is linked to the REST API of this server and to no other
// kind of resource. The servers of this package share one database under different base URLs and each links its own.
func (o *oauthSuite) assertLinkedToTheAPIOnly(t *testing.T) {
	t.Helper()
	links := linkedResources(t, builtinClientID)
	harness.Equal(t, "linked to the REST API", slices.Contains(links, o.apiResource()), true)
	for _, link := range links {
		harness.Equal(t, "a REST API resource: "+link, strings.HasSuffix(link, "/api/v1"), true)
	}
}

// scopesOf are the sorted scopes of a space separated scope value.
func scopesOf(scope string) []string { return slices.Sorted(slices.Values(strings.Fields(scope))) }

func (o *oauthSuite) apiFlow(t *testing.T) {
	tenant := harness.SeedTenant(t, "oauth-api")
	member := harness.SeedMember(t, tenant, harness.MemberOpts{Role: harness.RoleOwner})
	cookie := member.Cookie
	tokens := o.connectAPI(t, cookie)
	o.assertAPIGrant(t, tenant, tokens)
	o.assertAPIWhoami(t, tenant, member, tokens.AccessToken)
	o.assertBuiltinShown(t, cookie)
	o.assertAPIReadsAndWrites(t, tenant, tokens.AccessToken)
	o.assertInternalRefused(t, tenant, cookie, tokens.AccessToken)
	o.assertBuiltinIsForTheAPIOnly(t, cookie)

	// A refresh asks nothing and gives a token for the REST API again.
	rotated := harness.Decode[tokenSet](t, o.refreshGrant(t, builtinClientID, tokens.RefreshToken).RequireStatus(t, http.StatusOK))
	harness.Equal(t, "audience after a refresh", decodeJWT(t, rotated.AccessToken).payload["aud"], any(o.apiResource()))
	o.apiProjects(t, rotated.AccessToken)
}

// assertAPIWhoami asks who the token is: the built-in client, the user who approved it, their organization and role,
// until the token expires.
func (o *oauthSuite) assertAPIWhoami(t *testing.T, tenant harness.Tenant, member harness.Member, token string) {
	t.Helper()
	// The expiry is the one of the token, not one counted from this request.
	time.Sleep(1100 * time.Millisecond)
	got := harness.OK[map[string]any](t, harness.Get(t, o.s, harness.Bearer(token), "/api/v1/whoami"))
	credential, _ := got["credential"].(map[string]any)
	expiresAt, _ := credential["expiresAt"].(string)
	exp, _ := decodeJWT(t, token).payload["exp"].(float64)
	if want := time.Unix(int64(exp), 0); !harness.ParseTime(t, expiresAt).Equal(want) {
		t.Errorf("credential.expiresAt = %q, want the exp of the token, %s", expiresAt, want.UTC().Format(time.RFC3339))
	}
	delete(credential, "expiresAt")
	harness.Equal(t, "whoami", got, map[string]any{
		"credential": map[string]any{"type": "oauth", "id": builtinClientID, "name": "ctxflow CLI"},
		// The name of every seeded user and, for the organization, the label of the tenant.
		"user":         map[string]any{"id": member.UserID, "name": "it", "email": member.Email},
		"organization": map[string]any{"id": tenant.TenantID, "name": "oauth-api"},
		"role":         string(harness.RoleOwner),
		"project":      nil,
	})
}

// assertBuiltinIsForTheAPIOnly requires that the built-in client cannot ask for the MCP server, nor for the REST API
// without scope api.
func (o *oauthSuite) assertBuiltinIsForTheAPIOnly(t *testing.T, cookie string) {
	t.Helper()
	scope := o.builtinParams()
	scope.scope = "mcp offline_access"
	o.assertAuthorizeRefused(t, scope, cookie, "", "invalid_scope")
	resource := o.builtinParams()
	resource.resource = o.mcpResource()
	o.assertAuthorizeRefused(t, resource, cookie, "", "invalid_target")
	noAPIScope := o.builtinParams()
	noAPIScope.scope = "offline_access"
	o.assertAuthorizeRefused(t, noAPIScope, cookie, "", "invalid_scope")
}

// assertAPIGrant checks the token and the rows of the grant: the REST API, its scope, the organization of the consent.
func (o *oauthSuite) assertAPIGrant(t *testing.T, tenant harness.Tenant, tokens tokenSet) {
	t.Helper()
	harness.Equal(t, "scope", scopesOf(tokens.Scope), []string{"api", "offline_access"})
	payload := decodeJWT(t, tokens.AccessToken).payload
	for claim, want := range map[string]any{"aud": o.apiResource(), "azp": builtinClientID, "org": tenant.TenantID} {
		harness.Equal(t, claim, payload[claim], want)
	}
	userID, _ := payload["sub"].(string)
	consent := harness.Only(t, consentRows(t, userID, builtinClientID), "consent")
	harness.Equal(t, "consent organization", consent.ReferenceID, &tenant.TenantID)
	harness.Equal(t, "consent resources", consent.Resources, []string{o.apiResource()})
	harness.Equal(t, "consent scopes", slices.Sorted(slices.Values(consent.Scopes)), []string{"api", "offline_access"})
	o.assertLinkedToTheAPIOnly(t)
}

// assertBuiltinShown reads the client back on the consent screen and in the connected apps: its origin is builtin.
func (o *oauthSuite) assertBuiltinShown(t *testing.T, cookie string) {
	t.Helper()
	read := harness.OK[consentClient](t, harness.Get(t, o.s, harness.Credential{Cookie: cookie},
		consentClientPath(builtinClientID, builtinRedirect)))
	harness.Equal(t, "consent client", [4]any{read.ClientID, read.Name, read.Origin, read.RedirectURIRegistered},
		[4]any{builtinClientID, "ctxflow CLI", "builtin", true})
	app := harness.First(t, o.listConnectedApps(t, cookie), "connected app")
	harness.Equal(t, "connected app", [2]string{app.ClientName, app.Origin}, [2]string{"ctxflow CLI", "builtin"})
}

// assertAPIReadsAndWrites reads the projects and the export, then creates a project: answer, row and read back.
func (o *oauthSuite) assertAPIReadsAndWrites(t *testing.T, tenant harness.Tenant, token string) {
	t.Helper()
	cred := harness.Bearer(token)
	harness.Equal(t, "projects", o.apiProjects(t, token), []string{tenant.ProjectID})
	harness.ExportLines(t, o.s, cred, tenant.ProjectID)

	name := "api-" + uuid.NewString()[:8]
	created := harness.CreateProject(t, o.s, cred, name)
	harness.Equal(t, "created", [2]string{created.Name, created.TenantID}, [2]string{name, tenant.TenantID})
	row := harness.ProjectRowOf(t, created.ID)
	harness.Equal(t, "row", [2]string{row.Name, row.TenantID}, [2]string{name, tenant.TenantID})
	read := harness.OK[harness.Project](t, harness.Get(t, o.s, cred, harness.ProjectsPath+"/"+created.ID))
	harness.Equal(t, "read back", read, created)
}

// assertInternalRefused requires 403 on an internal operation the role of the user allows with a session, and on those
// that take only a session.
func (o *oauthSuite) assertInternalRefused(t *testing.T, tenant harness.Tenant, cookie, token string) {
	t.Helper()
	harness.Get(t, o.s, harness.Credential{Cookie: cookie}, serviceKeysPath).RequireStatus(t, http.StatusOK)
	before := harness.SnapshotTenant(t, tenant.TenantID)
	harness.AssertCode(t, harness.Get(t, o.s, harness.Bearer(token), serviceKeysPath), http.StatusForbidden, "FORBIDDEN")
	write := harness.API(t, o.s, harness.Bearer(token), http.MethodPost, serviceKeysPath,
		map[string]any{"name": "from-a-token", "role": "viewer"})
	harness.AssertCode(t, write, http.StatusForbidden, "FORBIDDEN")
	harness.AssertUnchanged(t, tenant.TenantID, before)
	for _, path := range []string{"/api/v1/account/oauth-consents", "/api/v1/entitlements", "/api/v1/rebuild"} {
		harness.AssertKeyNotAccepted(t, harness.Get(t, o.s, harness.Bearer(token), path))
	}
}

func (o *oauthSuite) apiAndMCPTokens(t *testing.T) {
	tenant, cookie := harness.SeedOwnedTenant(t, "oauth-api-audience")
	mcpTokens := o.connect(t, o.registerClient(t, newName("api-audience")), cookie)
	apiTokens := o.connectAPI(t, cookie)
	harness.Equal(t, "MCP token on MCP", o.mcp(t, mcpTokens.AccessToken).Status, http.StatusOK)
	o.apiProjects(t, apiTokens.AccessToken)

	before := harness.SnapshotTenant(t, tenant.TenantID)
	o.expectRestRefuses(t, mcpTokens.AccessToken)
	write := harness.API(t, o.s, harness.Bearer(mcpTokens.AccessToken), http.MethodPost, harness.ProjectsPath,
		map[string]any{"name": "from-mcp"})
	o.assertAPIRefusal(t, write)
	refused := o.mcp(t, apiTokens.AccessToken)
	harness.Equal(t, "API token on MCP", refused.Status, http.StatusUnauthorized)
	o.assertMCPChallenge(t, refused)
	harness.AssertUnchanged(t, tenant.TenantID, before)
}

// assertNoAPI requires that a client of another origin cannot reach the REST API by asking, neither with the scope nor
// with the resource, and that no code or consent comes of it.
func (o *oauthSuite) assertNoAPI(t *testing.T, clientID, cookie, userID string) {
	t.Helper()
	asking := []struct {
		name   string
		params authorizeParams
		error  string
	}{
		{"the scope", authorizeParams{scope: "api offline_access", noResource: true}, "invalid_scope"},
		{"the scope next to its own", authorizeParams{scope: "mcp api offline_access"}, "invalid_scope"},
		{"the resource", authorizeParams{resource: o.apiResource()}, "invalid_target"},
		{"the resource with no scope", authorizeParams{resource: o.apiResource(), noScope: true}, "invalid_target"},
	}
	for _, row := range asking {
		t.Run("asking for "+row.name, func(t *testing.T) {
			row.params.clientID = clientID
			o.assertAuthorizeRefused(t, row.params, cookie, "", row.error)
			harness.Equal(t, "codes", codeRows(t, userID, clientID), 0)
			harness.Equal(t, "consents", len(consentRows(t, userID, clientID)), 0)
		})
	}
}

// assertOmittingGivesMCP authorizes with no scope and no resource, then asks for the REST API on the token and refresh
// requests: the client only ever holds a token of the MCP server.
func (o *oauthSuite) assertOmittingGivesMCP(t *testing.T, clientID, cookie string) {
	t.Helper()
	g := o.grantFor(t, authorizeParams{clientID: clientID, noScope: true, noResource: true}, cookie)
	g.resource = o.mcpResource()
	tokens := harness.Decode[tokenSet](t, o.exchange(t, g, nil).RequireStatus(t, http.StatusOK))
	harness.Equal(t, "scope", scopesOf(tokens.Scope), []string{"mcp", "offline_access"})
	harness.Equal(t, "audience", decodeJWT(t, tokens.AccessToken).payload["aud"], any(o.mcpResource()))
	o.expectRestRefuses(t, tokens.AccessToken)

	for name, value := range map[string]string{"resource": o.apiResource(), "scope": "api"} {
		form := map[string]string{"grant_type": "refresh_token", "refresh_token": tokens.RefreshToken, "client_id": clientID, name: value}
		harness.Equal(t, "refresh asking for the "+name, o.tokenRequest(t, form).Status, http.StatusBadRequest)
	}
	other := o.grantFor(t, authorizeParams{clientID: clientID, noResource: true}, cookie)
	other.resource = o.apiResource()
	harness.Equal(t, "code exchange asking for the resource", o.exchange(t, other, nil).Status, http.StatusBadRequest)
}

func (o *oauthSuite) apiNotForRegistered(t *testing.T) {
	member := harness.SeedMember(t, harness.SeedTenant(t, "oauth-api-dcr"), harness.MemberOpts{})
	for _, scope := range []string{"api", "api offline_access", "mcp api offline_access"} {
		t.Run("registering with scope "+scope, func(t *testing.T) {
			o.assertRegistrationRefused(t, map[string]any{"redirect_uris": []string{redirectURI}, "scope": scope}, "invalid_client_metadata")
		})
	}
	r := register(t, o.s, map[string]any{
		"client_name": newName("api-dcr"), "redirect_uris": []string{redirectURI}, "token_endpoint_auth_method": "none",
	}).RequireStatus(t, http.StatusCreated)
	registered := harness.Decode[struct {
		ClientID string `json:"client_id"`
		Scope    string `json:"scope"`
	}](t, r)
	harness.Equal(t, "scope of a registration with none", scopesOf(registered.Scope), []string{"mcp", "offline_access"})
	harness.Equal(t, "resources", linkedResources(t, registered.ClientID), []string{o.mcpResource()})

	o.assertNoAPI(t, registered.ClientID, member.Cookie, member.UserID)
	o.assertOmittingGivesMCP(t, registered.ClientID, member.Cookie)
}

func (o *oauthSuite) apiNotForDocument(t *testing.T) {
	tenant := harness.SeedTenant(t, "oauth-api-cimd")
	for name, scope := range map[string]string{"api next to the MCP scopes": "api mcp offline_access", "api alone": "api", "no scope": ""} {
		t.Run("a document with "+name, func(t *testing.T) {
			member := harness.SeedMember(t, tenant, harness.MemberOpts{})
			clientID := "https://cimd.example.com/" + uuid.NewString() + ".json"
			o.publishCIMD(t, clientID, []string{redirectURI}, strings.Fields(scope)...)
			first := o.authorizeLocation(t, authorizeParams{clientID: clientID, noScope: true, noResource: true}, member.Cookie)
			harness.Equal(t, "first use goes to", first.Path, "/oauth/consent")
			stored := harness.One[[]string](t, `select scopes from oauth_client where client_id = $1`, clientID)
			harness.Equal(t, "stored scope api", slices.Contains(stored, "api"), false)
			harness.Equal(t, "linked to the REST API", slices.Contains(linkedResources(t, clientID), o.apiResource()), false)
			o.assertNoAPI(t, clientID, member.Cookie, member.UserID)
			o.assertOmittingGivesMCP(t, clientID, member.Cookie)
		})
	}
}

func (o *oauthSuite) apiRevoked(t *testing.T) {
	tenant, cookie := harness.SeedOwnedTenant(t, "oauth-api-revoke")
	tokens := o.connectAPI(t, cookie)
	o.apiProjects(t, tokens.AccessToken)
	userID, _ := decodeJWT(t, tokens.AccessToken).payload["sub"].(string)
	consent := harness.First(t, consentRows(t, userID, builtinClientID), "consent")
	// Two codes approved before the revocation: one is exchanged right after it, the other after a new approval.
	early, late := o.grantFor(t, o.builtinParams(), cookie), o.grantFor(t, o.builtinParams(), cookie)

	o.revokeConsent(t, cookie, consent.ID).RequireStatus(t, http.StatusOK)

	before := harness.SnapshotTenant(t, tenant.TenantID)
	o.assertAPIRefusal(t, harness.Get(t, o.s, harness.Bearer(tokens.AccessToken), harness.ProjectsPath))
	write := harness.API(t, o.s, harness.Bearer(tokens.AccessToken), http.MethodPost, harness.ProjectsPath,
		map[string]any{"name": "after-revoke"})
	o.assertAPIRefusal(t, write)
	// The project export and an operation that takes only a session refuse it the same way.
	for _, path := range []string{harness.ProjectsPath + "/" + tenant.ProjectID + "/export", "/api/v1/account/oauth-consents"} {
		o.assertAPIRefusal(t, harness.Get(t, o.s, harness.Bearer(tokens.AccessToken), path))
	}
	harness.Equal(t, "refresh", o.refreshGrant(t, builtinClientID, tokens.RefreshToken).Status, http.StatusBadRequest)
	harness.AssertUnchanged(t, tenant.TenantID, before)
	harness.Equal(t, "consents", len(consentRows(t, userID, builtinClientID)), 0)
	harness.Equal(t, "refresh tokens", len(refreshRows(t, userID, builtinClientID)), 0)
	harness.Equal(t, "connected apps", len(o.listConnectedApps(t, cookie)), 0)
	assertOAuthError(t, o.exchange(t, early, nil), http.StatusBadRequest, "invalid_grant")
	harness.Equal(t, "refresh tokens of a code exchanged after the revocation", len(refreshRows(t, userID, builtinClientID)), 0)

	o.assertNotRevived(t, cookie, userID, late, tokens)
}

// assertNotRevived approves the built-in client again: the code withheld from before the revocation and the tokens of the
// revoked session stay dead.
func (o *oauthSuite) assertNotRevived(t *testing.T, cookie, userID string, withheld granted, old tokenSet) {
	t.Helper()
	renewed := o.connectAPI(t, cookie)
	o.apiProjects(t, renewed.AccessToken)
	assertOAuthError(t, o.exchange(t, withheld, nil), http.StatusBadRequest, "invalid_grant")
	harness.Equal(t, "refresh tokens after the new approval", len(refreshRows(t, userID, builtinClientID)), 1)
	o.assertAPIRefusal(t, harness.Get(t, o.s, harness.Bearer(old.AccessToken), harness.ProjectsPath))
	harness.Equal(t, "old refresh token", o.refreshGrant(t, builtinClientID, old.RefreshToken).Status, http.StatusBadRequest)
}

func (o *oauthSuite) apiAlwaysAsks(t *testing.T) {
	_, cookie := harness.SeedOwnedTenant(t, "oauth-api-again")
	tokens := o.connectAPI(t, cookie)
	userID, _ := decodeJWT(t, tokens.AccessToken).payload["sub"].(string)

	again := o.authorizeLocation(t, o.builtinParams(), cookie)
	harness.Equal(t, "second authorize goes to", again.Path, "/oauth/consent")
	harness.Equal(t, "code", again.Query().Get("code"), "")
	silent := o.builtinParams()
	silent.prompt = "none"
	o.assertAuthorizeRefused(t, silent, cookie, "", "consent_required")
	harness.Equal(t, "codes", codeRows(t, userID, builtinClientID), 0)

	o.refreshGrant(t, builtinClientID, tokens.RefreshToken).RequireStatus(t, http.StatusOK)
	o.connectAPI(t, cookie)
	harness.Equal(t, "consents", len(consentRows(t, userID, builtinClientID)), 1)
}
