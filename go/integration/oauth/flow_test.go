//go:build integration

package oauth

import (
	"math"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// connectedApp is an entry of GET /api/v1/account/oauth-consents.
type connectedApp struct {
	ID               string
	ClientName       string
	Origin           string
	Host             *string
	RedirectsBound   bool
	OrganizationID   *string
	OrganizationName *string
	ApprovedAt       string
	LastUsedAt       *string
}

// listConnectedApps lists the apps the user of cookie has connected, in every organization.
func (o *oauthSuite) listConnectedApps(t *testing.T, cookie string) []connectedApp {
	t.Helper()
	return harness.OK[[]connectedApp](t, harness.Get(t, o.s, harness.Credential{Cookie: cookie}, "/api/v1/account/oauth-consents"))
}

func (o *oauthSuite) codeFlow(t *testing.T) {
	clientID := o.registerClient(t, newName("flow"))
	t.Run("lifecycle: authorize shows the consent page, accept records the consent and a code, the token exchange consumes it and issues the refresh token",
		func(t *testing.T) { o.flowLifecycle(t, clientID) })
	t.Run("deny redirects with access_denied and the state, and writes no consent and no code", func(t *testing.T) { o.denied(t, clientID) })
	t.Run("refuses a consent that asks for a scope the authorize request did not carry", func(t *testing.T) { o.consentScopeRefused(t, clientID) })
	t.Run("token request is refused and issues no token", func(t *testing.T) { o.tokenRefusals(t, clientID) })
	t.Run("a code used twice is refused as invalid_grant and everything the first use issued is revoked", func(t *testing.T) { o.codeReplay(t, clientID) })
	t.Run("approving a new app several times at the same time: every approval gives its own code and one consent remains", o.concurrentApprovals)
}

// concurrentApprovals approves a new client three times at once, as three tabs or three CLI logins of one user do. A
// race may not show in one attempt, so it repeats with several new clients.
func (o *oauthSuite) concurrentApprovals(t *testing.T) {
	for range 10 {
		o.approveAtOnce(t)
	}
}

func (o *oauthSuite) approveAtOnce(t *testing.T) {
	org := o.w.A
	userID, cookie := org.UserIDs[harness.RoleViewer], org.Cookies[harness.RoleViewer]
	name := newName("at-once")
	clientID := o.registerClient(t, name)

	verifiers := make([]string, 3)
	approvals := make([]any, len(verifiers))
	for i := range approvals {
		p := newPKCE()
		location := o.authorizeLocation(t, authorizeParams{clientID: clientID, challenge: p.challenge}, cookie)
		harness.Equal(t, "authorize goes to", location.Path, "/oauth/consent")
		verifiers[i] = p.verifier
		approvals[i] = map[string]any{"accept": true, "oauth_query": location.RawQuery}
	}
	answers := harness.APIConcurrently(t, o.s, harness.Credential{Cookie: cookie}, http.MethodPost, "/api/auth/oauth2/consent", approvals)

	// Every approval answers 200 and sends the browser back with a code of its own.
	codes := make([]string, len(answers))
	for i, answer := range answers {
		redirect := o.redirectOf(t, answer.RequireStatus(t, http.StatusOK))
		harness.Equal(t, "redirect", redirect.Scheme+"://"+redirect.Host+redirect.Path, redirectURI)
		codes[i] = redirect.Query().Get("code")
		if codes[i] == "" {
			t.Fatalf("no code in %s", redirect)
		}
	}
	harness.Equal(t, "distinct codes", len(slices.Compact(slices.Sorted(slices.Values(codes)))), len(codes))

	// Exactly one consent remains, with the approved scopes and resources.
	rows := consentRows(t, userID, clientID)
	harness.Equal(t, "consents", len(rows), 1)
	consent := harness.First(t, rows, "consent")
	harness.Equal(t, "reference_id", consent.ReferenceID, &org.Tenant.TenantID)
	harness.Equal(t, "resources", consent.Resources, []string{o.mcpResource()})
	harness.Equal(t, "scopes", slices.Sorted(slices.Values(consent.Scopes)), []string{"mcp", "offline_access"})

	// Every code is good for tokens, and the app is connected once.
	for i, code := range codes {
		g := granted{clientID: clientID, code: code, verifier: verifiers[i], redirectURI: redirectURI}
		tokens := harness.Decode[tokenSet](t, o.exchange(t, g, nil).RequireStatus(t, http.StatusOK))
		if tokens.AccessToken == "" || tokens.RefreshToken == "" {
			t.Errorf("code %d gives no tokens", i)
		}
	}
	apps := appsOf(o.listConnectedApps(t, cookie), name)
	harness.Equal(t, "connected apps of the client", appIDs(apps), []string{consent.ID})
}

func (o *oauthSuite) flowLifecycle(t *testing.T, clientID string) {
	org := o.w.A
	userID, cookie := org.UserIDs[harness.RoleViewer], org.Cookies[harness.RoleViewer]
	p := newPKCE()

	location := o.authorizeLocation(t, authorizeParams{clientID: clientID, challenge: p.challenge}, cookie)
	harness.Equal(t, "authorize goes to", location.Path, "/oauth/consent")
	// Authorize alone writes no consent and no code.
	harness.Equal(t, "consents after authorize", len(consentRows(t, userID, clientID)), 0)
	harness.Equal(t, "codes after authorize", codeRows(t, userID, clientID), 0)

	redirect := o.redirectOf(t, o.consentPost(t, cookie, map[string]any{"accept": true, "oauth_query": location.RawQuery}).RequireStatus(t, http.StatusOK))
	harness.Equal(t, "redirect", redirect.Scheme+"://"+redirect.Host+redirect.Path, redirectURI)
	harness.Equal(t, "state", redirect.Query().Get("state"), "s-1")
	code := redirect.Query().Get("code")
	if code == "" {
		t.Fatalf("no code in %s", redirect)
	}

	consent := o.assertAccepted(t, org, userID, clientID)
	tokens := harness.Decode[tokenSet](t, o.exchange(t, granted{clientID: clientID, code: code, verifier: p.verifier, redirectURI: redirectURI}, nil).RequireStatus(t, http.StatusOK))
	o.assertTokens(t, org, userID, clientID, tokens)
	o.assertExchanged(t, org, userID, clientID, consent)
	o.assertReadBack(t, org, cookie, consent, tokens)

	// A second authorize finds the consent and skips the page; the consent row is the same row.
	again := o.authorizeLocation(t, authorizeParams{clientID: clientID}, cookie)
	if again.Path == "/oauth/consent" {
		t.Error("a second authorize shows the consent page again")
	}
	if !again.Query().Has("code") {
		t.Errorf("a second authorize gives no code: %s", again)
	}
	harness.Equal(t, "consents", len(consentRows(t, userID, clientID)), 1)
}

// assertAccepted checks the side effects of the accept: one consent for the organization, one code that lives 10 minutes.
func (o *oauthSuite) assertAccepted(t *testing.T, org harness.WorldOrg, userID, clientID string) consentRow {
	t.Helper()
	rows := consentRows(t, userID, clientID)
	harness.Equal(t, "consents", len(rows), 1)
	consent := harness.First(t, rows, "consent")
	harness.Equal(t, "reference_id", consent.ReferenceID, &org.Tenant.TenantID)
	harness.Equal(t, "resources", consent.Resources, []string{o.mcpResource()})
	harness.Equal(t, "scopes", slices.Sorted(slices.Values(consent.Scopes)), []string{"mcp", "offline_access"})
	harness.Equal(t, "created_at = updated_at", consent.CreatedAt.UnixMilli(), consent.UpdatedAt.UnixMilli())
	ttl := harness.One[float64](t, `select extract(epoch from (expires_at - now()))::float8 from verification where value like $1 and value like $2`,
		"%"+userID+"%", "%"+clientID+"%")
	if ttl <= 540 || ttl > 600 {
		t.Errorf("the code lives %.0f s, want from 540 to 600", ttl)
	}
	harness.Equal(t, "refresh tokens", len(refreshRows(t, userID, clientID)), 0)
	return consent
}

// assertTokens checks the answer of the exchange and the access token (a JWT).
func (o *oauthSuite) assertTokens(t *testing.T, org harness.WorldOrg, userID, clientID string, tokens tokenSet) {
	t.Helper()
	harness.Equal(t, "token_type", tokens.TokenType, "Bearer")
	harness.Equal(t, "expires_in", tokens.ExpiresIn, 900)
	harness.Equal(t, "scope", slices.Sorted(slices.Values(strings.Fields(tokens.Scope))), []string{"mcp", "offline_access"})
	access := decodeJWT(t, tokens.AccessToken)
	harness.Equal(t, "alg", access.header["alg"], any("EdDSA"))
	harness.Equal(t, "typ", access.header["typ"], any("at+jwt"))
	want := map[string]any{"iss": o.s.BaseURL + "/api/auth", "aud": o.mcpResource(), "azp": clientID, "sub": userID, "org": org.Tenant.TenantID}
	for claim, value := range want {
		harness.Equal(t, claim, access.payload[claim], value)
	}
	scope, _ := access.payload["scope"].(string)
	if !slices.Contains(strings.Fields(scope), "mcp") {
		t.Errorf("the scope claim %q lacks mcp", scope)
	}
	exp, _ := access.payload["exp"].(float64)
	iat, _ := access.payload["iat"].(float64)
	harness.Equal(t, "exp - iat", exp-iat, 900.0)
}

// assertExchanged checks the side effects of the exchange: the code is gone, one refresh row with the grant of the
// consent, no opaque access token, the consent untouched.
func (o *oauthSuite) assertExchanged(t *testing.T, org harness.WorldOrg, userID, clientID string, consent consentRow) {
	t.Helper()
	harness.Equal(t, "codes", codeRows(t, userID, clientID), 0)
	rows := refreshRows(t, userID, clientID)
	harness.Equal(t, "refresh tokens", len(rows), 1)
	refresh := harness.First(t, rows, "refresh token")
	harness.Equal(t, "reference_id", refresh.ReferenceID, &org.Tenant.TenantID)
	harness.Equal(t, "resources", refresh.Resources, []string{o.mcpResource()})
	harness.Equal(t, "revoked", refresh.Revoked, (*time.Time)(nil))
	harness.Equal(t, "rotated_at", refresh.RotatedAt, (*time.Time)(nil))
	if refresh.AuthorizationCodeID == nil {
		t.Error("the refresh token has no authorization code")
	}
	if !slices.Contains(refresh.Scopes, "offline_access") {
		t.Errorf("refresh scopes %v lack offline_access", refresh.Scopes)
	}
	days := refresh.ExpiresAt.Sub(refresh.CreatedAt).Hours() / 24
	harness.Equal(t, "refresh token lifetime in days", math.Round(days), 30.0)
	harness.Equal(t, "opaque access tokens", harness.One[int](t,
		`select count(*)::int from oauth_access_token where client_id = $1 and user_id = $2`, clientID, userID), 0)
	harness.Equal(t, "consent updated_at", harness.First(t, consentRows(t, userID, clientID), "consent").UpdatedAt, consent.UpdatedAt)
}

// assertReadBack reads the grant back: the connected apps list, and the token on the MCP endpoint (this organization only).
func (o *oauthSuite) assertReadBack(t *testing.T, org harness.WorldOrg, cookie string, consent consentRow, tokens tokenSet) {
	t.Helper()
	apps := o.listConnectedApps(t, cookie)
	harness.Equal(t, "connected apps", len(apps), 1)
	app := harness.First(t, apps, "connected app")
	harness.Equal(t, "app", [5]any{app.ID, app.Origin, app.Host, app.RedirectsBound, app.OrganizationID},
		[5]any{consent.ID, "dcr", (*string)(nil), true, &org.Tenant.TenantID})
	harness.AssertTimeText(t, "approvedAt", app.ApprovedAt, consent.CreatedAt)
	if app.LastUsedAt == nil {
		t.Error("lastUsedAt is null")
	}
	harness.Equal(t, "projects of the token", harness.ProjectIDs(t, o.s, tokens.AccessToken), []string{org.Tenant.ProjectID})
}

func (o *oauthSuite) denied(t *testing.T, clientID string) {
	userID, cookie := o.w.A.UserIDs[harness.RoleAdmin], o.w.A.Cookies[harness.RoleAdmin]
	location := o.authorizeLocation(t, authorizeParams{clientID: clientID}, cookie)
	url := o.redirectOf(t, o.consentPost(t, cookie, map[string]any{"accept": false, "oauth_query": location.RawQuery}).RequireStatus(t, http.StatusOK))
	harness.Equal(t, "redirect", url.Scheme+"://"+url.Host+url.Path, redirectURI)
	harness.Equal(t, "error", url.Query().Get("error"), "access_denied")
	harness.Equal(t, "state", url.Query().Get("state"), "s-1")
	harness.Equal(t, "consents", len(consentRows(t, userID, clientID)), 0)
	harness.Equal(t, "codes", codeRows(t, userID, clientID), 0)
}

func (o *oauthSuite) consentScopeRefused(t *testing.T, clientID string) {
	userID, cookie := o.w.A.UserIDs[harness.RoleAdmin], o.w.A.Cookies[harness.RoleAdmin]
	location := o.authorizeLocation(t, authorizeParams{clientID: clientID, scope: "mcp"}, cookie)
	r := o.consentPost(t, cookie, map[string]any{"accept": true, "scope": "mcp offline_access", "oauth_query": location.RawQuery})
	assertOAuthError(t, r, http.StatusBadRequest, "invalid_request")
	harness.Equal(t, "consents", len(consentRows(t, userID, clientID)), 0)
	harness.Equal(t, "codes", codeRows(t, userID, clientID), 0)
}

func (o *oauthSuite) tokenRefusals(t *testing.T, clientID string) {
	refusals := []struct {
		name   string
		over   map[string]string
		status int
		error  string
	}{
		{"a wrong PKCE verifier", map[string]string{"code_verifier": harness.RandomToken(32)}, 400, "invalid_grant"},
		{"a redirect address that differs from the authorize request", map[string]string{"redirect_uri": "http://127.0.0.1:8123/other"}, 400, "invalid_grant"},
		{"no code verifier", map[string]string{"code_verifier": ""}, 400, "invalid_request"},
		{"an unknown grant type", map[string]string{"grant_type": "password"}, 400, "unsupported_grant_type"},
		// RFC 6749 5.2: 401 only when the client authenticated with an Authorization header.
		{"an unknown client", map[string]string{"client_id": "no-such-client"}, 400, "invalid_client"},
	}
	for _, row := range refusals {
		t.Run(row.name, func(t *testing.T) {
			userID, cookie := o.w.B.UserIDs[harness.RoleMember], o.w.B.Cookies[harness.RoleMember]
			g := o.grantCode(t, clientID, cookie, redirectURI)
			r := o.exchange(t, g, row.over)
			harness.Equal(t, "refresh tokens", len(refreshRows(t, userID, clientID)), 0)
			assertOAuthError(t, r, row.status, row.error)
		})
	}
}

func (o *oauthSuite) codeReplay(t *testing.T, clientID string) {
	userID, cookie := o.w.B.UserIDs[harness.RoleAdmin], o.w.B.Cookies[harness.RoleAdmin]
	g := o.grantCode(t, clientID, cookie, redirectURI)
	tokens := harness.Decode[tokenSet](t, o.exchange(t, g, nil).RequireStatus(t, http.StatusOK))
	harness.Equal(t, "refresh tokens after the first use", len(refreshRows(t, userID, clientID)), 1)

	assertOAuthError(t, o.exchange(t, g, nil), http.StatusBadRequest, "invalid_grant")
	// The refresh token of the first use is deleted: refreshing it fails.
	harness.Equal(t, "refresh tokens after the replay", len(refreshRows(t, userID, clientID)), 0)
	assertOAuthError(t, o.refreshGrant(t, clientID, tokens.RefreshToken), http.StatusBadRequest, "invalid_grant")
	// The consent is untouched.
	harness.Equal(t, "consents", len(consentRows(t, userID, clientID)), 1)
}

func (o *oauthSuite) refresh(t *testing.T) {
	clientID := o.registerClient(t, newName("refresh"))
	otherClientID := o.registerClient(t, newName("refresh-other"))
	t.Run("lifecycle: rotates the token, answers a replay inside 30 s with the same tokens, and revokes every grant of the user and client on a reuse after the window",
		func(t *testing.T) { o.refreshLifecycle(t, clientID) })
	t.Run("refuses a bad refresh request and changes no row", func(t *testing.T) { o.refreshRefusals(t, clientID, otherClientID) })
}

func (o *oauthSuite) refreshLifecycle(t *testing.T, clientID string) {
	userID, tenantA := o.both.userID, o.w.A.Tenant
	// The same user holds a grant in each of two organizations for this client.
	inA := o.connect(t, clientID, o.both.cookieA)
	inB := o.connect(t, clientID, o.both.cookieB)
	harness.Equal(t, "consents", len(consentRows(t, userID, clientID)), 2)
	oldRow := harness.First(t, inOrganization(refreshRows(t, userID, clientID), tenantA.TenantID), "refresh row of organization A")

	rotated := harness.Decode[tokenSet](t, o.refreshGrant(t, clientID, inA.RefreshToken).RequireStatus(t, http.StatusOK))
	harness.Equal(t, "expires_in", rotated.ExpiresIn, 900)
	if rotated.RefreshToken == inA.RefreshToken || rotated.AccessToken == inA.AccessToken {
		t.Error("a refresh gives back one of the old tokens")
	}

	rows := inOrganization(refreshRows(t, userID, clientID), tenantA.TenantID)
	harness.Equal(t, "refresh rows of A", len(rows), 2)
	old := harness.Find(t, rows, "the old refresh row", func(r refreshRow) bool { return r.ID == oldRow.ID })
	next := harness.Find(t, rows, "the new refresh row", func(r refreshRow) bool { return r.ID != oldRow.ID })
	rotatedAt := harness.Deref(t, old.RotatedAt, "old rotated_at")
	if old.Revoked == nil {
		t.Error("the old refresh token is not revoked")
	}
	window := harness.Deref(t, old.RotationReplayExpiresAt, "rotation_replay_expires_at").Sub(rotatedAt).Seconds()
	harness.Equal(t, "replay window in seconds", math.Round(window), 30.0)
	harness.Equal(t, "new row", [3]any{next.Revoked, next.ReferenceID, next.Resources},
		[3]any{(*time.Time)(nil), &tenantA.TenantID, []string{o.mcpResource()}})
	harness.Equal(t, "new scopes", next.Scopes, oldRow.Scopes)
	harness.Equal(t, "projects of the token", harness.ProjectIDs(t, o.s, rotated.AccessToken), []string{tenantA.ProjectID})

	// A replay inside the window gives the same refresh token.
	replay := harness.Decode[tokenSet](t, o.refreshGrant(t, clientID, inA.RefreshToken).RequireStatus(t, http.StatusOK))
	harness.Equal(t, "replayed refresh token", replay.RefreshToken, rotated.RefreshToken)

	// Past the window (state set by SQL: the window is 30 s of wall clock), a reuse is refused and the grants of the
	// user for this client are deleted in every organization.
	harness.Exec(t, `update oauth_refresh_token set rotation_replay_expires_at = now() - interval '1 second' where id = $1`, oldRow.ID)
	assertOAuthError(t, o.refreshGrant(t, clientID, inA.RefreshToken), http.StatusBadRequest, "invalid_grant")
	harness.Equal(t, "refresh rows", len(refreshRows(t, userID, clientID)), 0)
	for _, token := range []string{rotated.RefreshToken, inB.RefreshToken} {
		harness.Equal(t, "refresh of a dead token", o.refreshGrant(t, clientID, token).Status, http.StatusBadRequest)
	}
	// The consents stay: the user can connect again without the page.
	harness.Equal(t, "consents", len(consentRows(t, userID, clientID)), 2)
}

func (o *oauthSuite) refreshRefusals(t *testing.T, clientID, otherClientID string) {
	refusals := []struct {
		name  string
		form  func(tokens tokenSet) map[string]string
		error string
	}{
		{"a scope the token does not have", func(tk tokenSet) map[string]string {
			return map[string]string{"grant_type": "refresh_token", "refresh_token": tk.RefreshToken, "client_id": clientID, "scope": "mcp admin"}
		}, "invalid_scope"},
		{"another client's id", func(tk tokenSet) map[string]string {
			return map[string]string{"grant_type": "refresh_token", "refresh_token": tk.RefreshToken, "client_id": otherClientID}
		}, "invalid_grant"},
		{"no refresh token", func(tokenSet) map[string]string {
			return map[string]string{"grant_type": "refresh_token", "client_id": clientID}
		}, "invalid_request"},
		{"a resource the token does not carry", func(tk tokenSet) map[string]string {
			return map[string]string{"grant_type": "refresh_token", "refresh_token": tk.RefreshToken, "client_id": clientID, "resource": "https://unknown.example.com/api"}
		}, "invalid_target"},
	}
	for _, row := range refusals {
		t.Run(row.name, func(t *testing.T) {
			tokens := o.connect(t, clientID, o.w.B.Cookies[harness.RoleViewer])
			before := oauthDigest(t, clientID, "")
			assertOAuthError(t, o.tokenRequest(t, row.form(tokens)), http.StatusBadRequest, row.error)
			harness.Equal(t, "OAuth rows", oauthDigest(t, clientID, ""), before)
		})
	}
}

func (o *oauthSuite) revokeEndpoint(t *testing.T) {
	clientID := o.registerClient(t, newName("revoke"))
	t.Run("lifecycle: revokes a refresh token (row kept, marked revoked), refuses a second revoke, and a refresh is invalid_grant; the access token still works",
		func(t *testing.T) { o.revokeLifecycle(t, clientID) })
	t.Run("answers 200 and changes nothing for a token that belongs to another client", func(t *testing.T) { o.revokeOtherClient(t, clientID) })
	t.Run("refuses to revoke a JWT access token and an unknown token, and changes no row", func(t *testing.T) { o.revokeUnrevokable(t, clientID) })
}

// revoke calls the revocation endpoint (RFC 7009) for a token of clientID.
func (o *oauthSuite) revoke(t *testing.T, clientID, token, hint string) harness.Resp {
	t.Helper()
	return o.postForm(t, "/api/auth/oauth2/revoke", map[string]string{"token": token, "client_id": clientID, "token_type_hint": hint})
}

func (o *oauthSuite) revokeLifecycle(t *testing.T, clientID string) {
	userID, cookie := o.w.A.UserIDs[harness.RoleMember], o.w.A.Cookies[harness.RoleMember]
	tokens := o.connect(t, clientID, cookie)
	// A second grant of the same user and client: the family that a repeated revoke invalidates.
	sibling := o.connect(t, clientID, cookie)
	o.revoke(t, clientID, tokens.RefreshToken, "refresh_token").RequireStatus(t, http.StatusOK)
	row := harness.First(t, refreshRows(t, userID, clientID), "refresh row")
	if row.Revoked == nil {
		t.Error("the refresh row is not marked revoked")
	}
	// Consent unchanged; the JWT cannot be revoked server side.
	harness.Equal(t, "consents", len(consentRows(t, userID, clientID)), 1)
	harness.Equal(t, "access token", o.mcp(t, tokens.AccessToken).Status, http.StatusOK)
	// The sibling grant is untouched by the first revoke.
	revoked := slices.DeleteFunc(refreshRows(t, userID, clientID), func(r refreshRow) bool { return r.Revoked == nil })
	harness.Equal(t, "revoked rows", len(revoked), 1)
	// Read back: refresh is refused.
	assertOAuthError(t, o.refreshGrant(t, clientID, tokens.RefreshToken), http.StatusBadRequest, "invalid_grant")
	// A second revoke of the same token is refused.
	assertOAuthError(t, o.revoke(t, clientID, tokens.RefreshToken, "refresh_token"), http.StatusBadRequest, "invalid_request")
	// The repeated revoke invalidated the family of (client, user): the sibling grant is dead too.
	assertOAuthError(t, o.refreshGrant(t, clientID, sibling.RefreshToken), http.StatusBadRequest, "invalid_grant")
}

func (o *oauthSuite) revokeOtherClient(t *testing.T, clientID string) {
	other := o.registerClient(t, newName("revoke-other"))
	tokens := o.connect(t, other, o.w.B.Cookies[harness.RoleOwner])
	before := oauthDigest(t, other, "")
	o.revoke(t, clientID, tokens.RefreshToken, "refresh_token").RequireStatus(t, http.StatusOK)
	harness.Equal(t, "OAuth rows", oauthDigest(t, other, ""), before)
	harness.Equal(t, "refresh", o.refreshGrant(t, other, tokens.RefreshToken).Status, http.StatusOK)
}

func (o *oauthSuite) revokeUnrevokable(t *testing.T, clientID string) {
	tokens := o.connect(t, clientID, o.w.A.Cookies[harness.RoleViewer])
	before := oauthDigest(t, clientID, "")
	assertOAuthError(t, o.revoke(t, clientID, tokens.AccessToken, "access_token"), http.StatusBadRequest, "unsupported_token_type")
	assertOAuthError(t, o.revoke(t, clientID, harness.RandomToken(24), "refresh_token"), http.StatusBadRequest, "invalid_request")
	harness.Equal(t, "OAuth rows", oauthDigest(t, clientID, ""), before)
}
