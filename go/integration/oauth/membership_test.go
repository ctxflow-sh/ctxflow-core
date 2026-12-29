//go:build integration

package oauth

import (
	"net/http"
	"testing"

	"github.com/google/uuid"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

func (o *oauthSuite) rejoinWipes(t *testing.T) {
	clientID := o.registerClient(t, newName("join"))
	org := o.w.B
	tenantC := harness.SeedTenant(t, "oauth-join")
	// An owner, so the last-owner guard lets the members come and go.
	harness.SeedSession(t, tenantC)
	email := "join-" + uuid.NewString() + "@example.test"
	inB := harness.SeedMember(t, org.Tenant, harness.MemberOpts{Role: harness.RoleMember, Email: email})
	inC := harness.SeedMember(t, tenantC, harness.MemberOpts{Role: harness.RoleMember, Email: email})
	o.connect(t, clientID, inB.Cookie)
	o.connect(t, clientID, inC.Cookie)
	harness.Equal(t, "consents", len(consentRows(t, inB.UserID, clientID)), 2)

	// Leaves B without the leave hook (a state the API cannot leave behind), then the owner of B invites the user back
	// and the user accepts.
	harness.Exec(t, `delete from member where organization_id = $1 and user_id = $2`, org.Tenant.TenantID, inB.UserID)
	invited := harness.API(t, o.s, org.As(harness.RoleOwner), http.MethodPost, "/api/v1/auth/organization/invite-member",
		map[string]any{"email": email, "role": "member"}).RequireStatus(t, http.StatusOK)
	invited.ValidateContract(t)
	invitation := harness.Decode[struct{ ID string }](t, invited)
	harness.API(t, o.s, harness.Credential{Cookie: inC.Cookie}, http.MethodPost, "/api/v1/auth/organization/accept-invitation",
		map[string]any{"invitationId": invitation.ID}).RequireStatus(t, http.StatusOK)

	remaining := consentRows(t, inB.UserID, clientID)
	harness.Equal(t, "consent organizations", referenceIDs(t, remaining, consentReference), []string{tenantC.TenantID})
	harness.Equal(t, "refresh organizations", referenceIDs(t, refreshRows(t, inB.UserID, clientID), refreshReference), []string{tenantC.TenantID})
	listed := appsOf(o.listConnectedApps(t, inC.Cookie), "join-")
	harness.Equal(t, "listed organizations", appOrganizations(listed), []string{tenantC.TenantID})
}

func (o *oauthSuite) sweep(t *testing.T) {
	live := o.registerClient(t, newName("sweep-live"))
	idle := o.registerClient(t, newName("sweep-idle"))
	userID := o.w.A.UserIDs[harness.RoleViewer]
	o.connect(t, live, o.w.A.Cookies[harness.RoleViewer])
	// Rows the API only produces after the wall clock moves: built by SQL.
	harness.Exec(t, `update oauth_client set created_at = now() - interval '100 days' where client_id = any($1)`, []string{live, idle})
	oldCode := "sweep-" + uuid.NewString()
	harness.Exec(t, `insert into verification (id, identifier, value, expires_at) values ($1, $1, '{}', now() - interval '1 hour')`, oldCode)
	stale, recent := uuid.NewString(), uuid.NewString()
	for id, ago := range map[string]string{stale: "8 days", recent: "1 day"} {
		harness.Exec(t, `insert into oauth_refresh_token (id, token, client_id, user_id, reference_id, scopes, expires_at, created_at)
			values ($1, $2, $3, $4, $5, $6, now() - $7::interval, now() - interval '40 days')`,
			id, "tok-"+id, live, userID, o.w.A.Tenant.TenantID, []string{"mcp"}, ago)
	}

	// The built-in client, as idle as it can be: old, with no consent and no token.
	harness.Exec(t, `delete from oauth_refresh_token where client_id = $1`, builtinClientID)
	harness.Exec(t, `delete from oauth_consent where client_id = $1`, builtinClientID)
	harness.Exec(t, `update oauth_client set created_at = now() - interval '400 days', updated_at = now() - interval '400 days'
		where client_id = $1`, builtinClientID)
	harness.Equal(t, "built-in client before", clientExists(t, builtinClientID), true)

	harness.RunTaskUntil(t, o.s, harness.TaskAuthSweep, func() bool {
		return harness.One[int](t, `select count(*)::int from verification where id = $1`, oldCode) == 0
	}, 0)

	exists := func(query string, id string) bool { return len(harness.Rows[int](t, query, id)) > 0 }
	harness.Equal(t, "stale refresh token", exists(`select 1 from oauth_refresh_token where id = $1`, stale), false)
	harness.Equal(t, "recent refresh token", exists(`select 1 from oauth_refresh_token where id = $1`, recent), true)
	harness.Equal(t, "idle client", clientExists(t, idle), false)
	// A client with a recent consent stays, with its consent.
	harness.Equal(t, "live client", clientExists(t, live), true)
	harness.Equal(t, "live consents", len(consentRows(t, userID, live)), 1)
	harness.Equal(t, "built-in client", clientExists(t, builtinClientID), true)
	o.assertLinkedToTheAPIOnly(t)
}

func (o *oauthSuite) tokenOrganization(t *testing.T) {
	clientID := o.registerClient(t, newName("orgs"))
	tokA := o.connect(t, clientID, o.both.cookieA)
	tokB := o.connect(t, clientID, o.both.cookieB)
	harness.Equal(t, "projects of A's token", harness.ProjectIDs(t, o.s, tokA.AccessToken), []string{o.w.A.Tenant.ProjectID})
	harness.Equal(t, "projects of B's token", harness.ProjectIDs(t, o.s, tokB.AccessToken), []string{o.w.B.Tenant.ProjectID})
	harness.Equal(t, "org of A's token", decodeJWT(t, tokA.AccessToken).payload["org"], any(o.w.A.Tenant.TenantID))
	harness.Equal(t, "org of B's token", decodeJWT(t, tokB.AccessToken).payload["org"], any(o.w.B.Tenant.TenantID))
}
