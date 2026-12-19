//go:build integration

package oauth

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// getConsentClient reads the consent screen of a client as the session cookie ("" sends none).
func (o *oauthSuite) getConsentClient(t *testing.T, cookie, path string) harness.Resp {
	t.Helper()
	headers := map[string]string{}
	if cookie != "" {
		headers["Cookie"] = cookie
	}
	return harness.Raw(t, o.s, http.MethodGet, path, headers, nil)
}

func (o *oauthSuite) consentClient(t *testing.T) {
	clientID := o.registerClient(t, newName("consent-client"))
	t.Run("returns the client, whether the redirect is registered and the caller's organizations with roles, sorted by name",
		func(t *testing.T) { o.consentClientRead(t, clientID) })
	t.Run("lists only the organizations of the caller: a viewer of B does not see A", func(t *testing.T) {
		r := o.getConsentClient(t, o.w.B.Cookies[harness.RoleViewer], consentClientPath(clientID, "")).RequireStatus(t, http.StatusOK)
		r.ValidateContract(t)
		body := harness.Decode[consentClient](t, r)
		harness.Equal(t, "organizations", len(body.Organizations), 1)
		org := harness.First(t, body.Organizations, "organization")
		harness.Equal(t, "organization", [2]string{org.ID, org.Role}, [2]string{o.w.B.Tenant.TenantID, "viewer"})
	})
	t.Run("answers an error and changes nothing", func(t *testing.T) { o.consentClientErrors(t, clientID) })
	t.Run("is session only: service keys and personal tokens get 401", func(t *testing.T) {
		for _, c := range harness.APICredentials(o.w.A) {
			if c.Credential.Cookie != "" {
				continue
			}
			harness.Equal(t, c.Name, harness.Get(t, o.s, c.Credential, consentClientPath(clientID, "")).Status, http.StatusUnauthorized)
		}
	})
	t.Run("answers 404 for a disabled client, while its consents stay listed and its token stops", o.disabledClient)
}

func (o *oauthSuite) consentClientRead(t *testing.T, clientID string) {
	r := o.getConsentClient(t, o.both.cookieA, consentClientPath(clientID, redirectURI)).RequireStatus(t, http.StatusOK)
	r.ValidateContract(t)
	body := harness.Decode[consentClient](t, r)
	harness.Equal(t, "client", [3]any{body.ClientID, body.Origin, body.RedirectURIRegistered}, [3]any{clientID, "dcr", true})
	roles := map[string]string{}
	var names []string
	for _, org := range body.Organizations {
		roles[org.ID] = org.Role
		names = append(names, org.Name)
	}
	harness.Equal(t, "role in A", roles[o.w.A.Tenant.TenantID], "member")
	harness.Equal(t, "role in B", roles[o.w.B.Tenant.TenantID], "member")
	if !slices.IsSortedFunc(names, strings.Compare) {
		t.Errorf("the organizations are not sorted by name: %v", names)
	}

	owner := harness.Credential{Cookie: o.w.A.Cookies[harness.RoleOwner]}
	unregistered := harness.OK[consentClient](t, harness.Get(t, o.s, owner, consentClientPath(clientID, "http://127.0.0.1:1/x")))
	harness.Equal(t, "unregistered redirect", unregistered.RedirectURIRegistered, false)
	none := harness.OK[consentClient](t, harness.Get(t, o.s, owner, consentClientPath(clientID, "")))
	harness.Equal(t, "no redirect", none.RedirectURIRegistered, true)
}

func (o *oauthSuite) consentClientErrors(t *testing.T, clientID string) {
	rows := []struct {
		name   string
		path   string
		cookie string
		status int
		code   string
	}{
		{"no session", "/api/v1/oauth/consent-client?clientId=" + clientID, "", 401, "UNAUTHORIZED"},
		{"an unknown client", "/api/v1/oauth/consent-client?clientId=no-such-client", o.w.A.Cookies[harness.RoleOwner], 404, "NOT_FOUND"},
		{"no clientId", "/api/v1/oauth/consent-client?", o.w.A.Cookies[harness.RoleOwner], 400, "VALIDATION"},
		{"a clientId over 2048 characters", "/api/v1/oauth/consent-client?clientId=" + strings.Repeat("x", 2049), o.w.A.Cookies[harness.RoleOwner], 400, "VALIDATION"},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			before := harness.SnapshotTenant(t, o.w.A.Tenant.TenantID)
			harness.AssertCode(t, o.getConsentClient(t, row.cookie, row.path), row.status, row.code)
			harness.AssertUnchanged(t, o.w.A.Tenant.TenantID, before)
		})
	}
}

func (o *oauthSuite) disabledClient(t *testing.T) {
	disabledID := o.registerClient(t, newName("disabled"))
	cookie := o.w.B.Cookies[harness.RoleAdmin]
	tokens := o.connect(t, disabledID, cookie)
	harness.Equal(t, "token before", o.mcp(t, tokens.AccessToken).Status, http.StatusOK)
	o.s.OAuthClient(t, "disable", disabledID)
	disabled := harness.One[*bool](t, `select disabled from oauth_client where client_id = $1`, disabledID)
	harness.Equal(t, "disabled", disabled, harness.Ptr(true))
	harness.Equal(t, "consent screen", o.getConsentClient(t, cookie, consentClientPath(disabledID, "")).Status, http.StatusNotFound)
	harness.Equal(t, "token after", o.mcp(t, tokens.AccessToken).Status, http.StatusUnauthorized)
	listed := slices.ContainsFunc(o.listConnectedApps(t, cookie), func(a connectedApp) bool { return strings.HasPrefix(a.ClientName, "disabled-") })
	harness.Equal(t, "the consent stays listed", listed, true)
}
