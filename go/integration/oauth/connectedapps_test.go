//go:build integration

package oauth

import (
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// appRoutes are the two routes of the connected apps: the list and the revoke of one (the id is ignored by 401).
var appRoutes = []struct{ method, path string }{
	{http.MethodGet, "/api/v1/account/oauth-consents"},
	{http.MethodPost, "/api/v1/account/oauth-consents/x/revoke"},
}

// revokeConsent revokes a connected app of the user of cookie.
func (o *oauthSuite) revokeConsent(t *testing.T, cookie, consentID string) harness.Resp {
	t.Helper()
	return harness.API(t, o.s, harness.Credential{Cookie: cookie}, http.MethodPost,
		"/api/v1/account/oauth-consents/"+url.PathEscape(consentID)+"/revoke", map[string]any{})
}

// appsOf keeps the connected apps whose client name starts with prefix.
func appsOf(apps []connectedApp, prefix string) []connectedApp {
	return slices.DeleteFunc(slices.Clone(apps), func(a connectedApp) bool { return !strings.HasPrefix(a.ClientName, prefix) })
}

func (o *oauthSuite) connectedApps(t *testing.T) {
	clientID := o.registerClient(t, newName("apps"))
	t.Run("lifecycle: lists the caller's grants of every organization newest first, and revoking one ends that grant only",
		func(t *testing.T) { o.appsLifecycle(t, clientID) })
	t.Run("the role of the org revokes their own grant", func(t *testing.T) {
		for _, role := range harness.OrgRoles {
			t.Run(string(role), func(t *testing.T) { o.revokeOwnGrant(t, clientID, role) })
		}
	})
	t.Run("answers 404 for another user's consent, another organization's consent and an unknown id, and changes nothing",
		func(t *testing.T) { o.revokeForeignConsent(t, clientID) })
	t.Run("with no credential and the exact Origin is 401 UNAUTHORIZED", func(t *testing.T) {
		for _, route := range appRoutes {
			t.Run(route.method+" "+route.path, func(t *testing.T) { o.appsNoCredential(t, route.method, route.path) })
		}
	})
	t.Run("with an invalid Bearer credential is 401", func(t *testing.T) {
		for _, route := range appRoutes {
			t.Run(route.method+" "+route.path, func(t *testing.T) {
				var body any
				if route.method == http.MethodPost {
					body = map[string]any{}
				}
				r := harness.API(t, o.s, harness.Bearer("not-a-credential"), route.method, route.path, body)
				harness.Equal(t, "status", r.Status, http.StatusUnauthorized)
			})
		}
	})
	t.Run("is session only: service keys and personal tokens get 401 on list and revoke", o.appsSessionOnly)
}

func (o *oauthSuite) appsLifecycle(t *testing.T, clientID string) {
	userID, cookieA := o.both.userID, o.both.cookieA
	tenantA, tenantB := o.w.A.Tenant.TenantID, o.w.B.Tenant.TenantID
	tokA := o.connect(t, clientID, cookieA)
	// Grant times have a resolution of one second: the second grant must be newer.
	time.Sleep(1100 * time.Millisecond)
	tokB := o.connect(t, clientID, o.both.cookieB)
	// Another user of org A holds a grant of the same client: it must survive.
	bystander := o.connect(t, clientID, o.w.A.Cookies[harness.RoleAdmin])

	consents := consentRows(t, userID, clientID)
	inOrg := func(tenantID string) func(consentRow) bool {
		return func(r consentRow) bool { return r.ReferenceID != nil && *r.ReferenceID == tenantID }
	}
	rowA := harness.Find(t, consents, "the consent of A", inOrg(tenantA))
	rowB := harness.Find(t, consents, "the consent of B", inOrg(tenantB))
	if !rowB.CreatedAt.After(rowA.CreatedAt) {
		t.Errorf("consent of B (%s) is not newer than the one of A (%s)", rowB.CreatedAt, rowA.CreatedAt)
	}
	mine := appsOf(o.listConnectedApps(t, cookieA), "apps-")
	harness.Equal(t, "organizations, newest first", appOrganizations(mine), []string{tenantB, tenantA})
	harness.Equal(t, "ids, newest first", appIDs(mine), []string{rowB.ID, rowA.ID})
	refreshA := inOrganization(refreshRows(t, userID, clientID), tenantA)
	newestRefresh := slices.Clone(refreshA)
	slices.Reverse(newestRefresh)
	lastRefresh := harness.First(t, newestRefresh, "refresh row of A")
	appA := harness.Find(t, mine, "the app of A", func(a connectedApp) bool { return a.OrganizationID != nil && *a.OrganizationID == tenantA })
	lastUsed := harness.ParseTime(t, harness.Deref(t, appA.LastUsedAt, "lastUsedAt"))
	if gap := lastUsed.Sub(lastRefresh.CreatedAt).Abs(); gap > 15*time.Minute {
		t.Errorf("lastUsedAt is %s from the last refresh token, want at most 15 minutes", gap)
	}

	beforeOther := oauthDigest(t, clientID, o.w.A.UserIDs[harness.RoleAdmin])
	beforeB := harness.SnapshotTenant(t, tenantB)
	r := o.revokeConsent(t, cookieA, rowA.ID).RequireStatus(t, http.StatusOK)
	r.ValidateContract(t)
	harness.Equal(t, "answer", r.Map(t), map[string]any{"ok": true})

	// Side effects: this consent and its refresh tokens are gone; the other org, the other user and the client stay.
	harness.Equal(t, "consents", len(consentRows(t, userID, clientID)), 1)
	harness.Equal(t, "refresh organizations", referenceIDs(t, refreshRows(t, userID, clientID), refreshReference), []string{tenantB})
	harness.Equal(t, "rows of the other user", oauthDigest(t, clientID, o.w.A.UserIDs[harness.RoleAdmin]), beforeOther)
	harness.Equal(t, "client", clientExists(t, clientID), true)
	harness.AssertUnchanged(t, tenantB, beforeB)

	// Read back: the list, the old tokens, the refresh.
	harness.Equal(t, "ids after", appIDs(appsOf(o.listConnectedApps(t, cookieA), "apps-")), []string{rowB.ID})
	harness.Equal(t, "revoked access token", o.mcp(t, tokA.AccessToken).Status, http.StatusUnauthorized)
	harness.Equal(t, "revoked refresh token", o.refreshGrant(t, clientID, tokA.RefreshToken, nil).Status, http.StatusBadRequest)
	harness.Equal(t, "access token of B", o.mcp(t, tokB.AccessToken).Status, http.StatusOK)
	harness.Equal(t, "access token of the bystander", o.mcp(t, bystander.AccessToken).Status, http.StatusOK)
	harness.Equal(t, "refresh token of B", o.refreshGrant(t, clientID, tokB.RefreshToken, nil).Status, http.StatusOK)

	// A second revoke of the same id: the consent no longer exists.
	harness.Equal(t, "second revoke", o.revokeConsent(t, cookieA, rowA.ID).Status, http.StatusNotFound)
}

func appOrganizations(apps []connectedApp) []string {
	out := make([]string, len(apps))
	for i, a := range apps {
		if a.OrganizationID != nil {
			out[i] = *a.OrganizationID
		}
	}
	return out
}

func appIDs(apps []connectedApp) []string {
	out := make([]string, len(apps))
	for i, a := range apps {
		out[i] = a.ID
	}
	return out
}

func (o *oauthSuite) revokeOwnGrant(t *testing.T, clientID string, role harness.Role) {
	org := o.w.B
	userID, cookie := org.UserIDs[role], org.Cookies[role]
	o.connect(t, clientID, cookie)
	row := harness.First(t, consentRows(t, userID, clientID), "consent")
	o.revokeConsent(t, cookie, row.ID).RequireStatus(t, http.StatusOK)
	harness.Equal(t, "consents", len(consentRows(t, userID, clientID)), 0)
	harness.Equal(t, "refresh tokens", len(refreshRows(t, userID, clientID)), 0)
}

func (o *oauthSuite) revokeForeignConsent(t *testing.T, clientID string) {
	userID := o.w.A.UserIDs[harness.RoleMember]
	o.connect(t, clientID, o.w.A.Cookies[harness.RoleMember])
	foreign := harness.First(t, consentRows(t, userID, clientID), "consent")
	beforeA, beforeB := harness.SnapshotTenant(t, o.w.A.Tenant.TenantID), harness.SnapshotTenant(t, o.w.B.Tenant.TenantID)
	digest := oauthDigest(t, clientID, userID)
	attempts := []struct{ name, cookie, id string }{
		{"another user of the organization", o.w.A.Cookies[harness.RoleViewer], foreign.ID},
		{"another organization", o.w.B.Cookies[harness.RoleOwner], foreign.ID},
		{"an unknown id", o.w.A.Cookies[harness.RoleOwner], "no-such-" + uuid.NewString()},
	}
	for _, a := range attempts {
		harness.AssertCode(t, o.revokeConsent(t, a.cookie, a.id), http.StatusNotFound, "NOT_FOUND")
	}
	harness.Equal(t, "rows of the user", oauthDigest(t, clientID, userID), digest)
	harness.AssertUnchanged(t, o.w.A.Tenant.TenantID, beforeA)
	harness.AssertUnchanged(t, o.w.B.Tenant.TenantID, beforeB)
}

func (o *oauthSuite) appsNoCredential(t *testing.T, method, path string) {
	headers := map[string]string{"Origin": o.s.BaseURL, "Content-Type": "application/json"}
	var body []byte
	if method == http.MethodPost {
		body = []byte("{}")
	}
	harness.AssertCode(t, harness.Raw(t, o.s, method, path, headers, body), http.StatusUnauthorized, "UNAUTHORIZED")
}

func (o *oauthSuite) appsSessionOnly(t *testing.T) {
	for _, c := range harness.APICredentials(o.w.A) {
		if c.Credential.Cookie != "" {
			continue
		}
		for _, route := range appRoutes {
			var body any
			if route.method == http.MethodPost {
				body = map[string]any{}
			}
			r := harness.API(t, o.s, c.Credential, route.method, route.path, body)
			harness.Equal(t, c.Name+" "+route.method+" "+route.path, r.Status, http.StatusUnauthorized)
		}
	}
}
