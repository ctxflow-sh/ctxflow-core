//go:build integration

package oauth

import (
	"cmp"
	"testing"

	"github.com/google/uuid"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

func (o *oauthSuite) authorize(t *testing.T) {
	clientID := o.registerClient(t, newName("authorize"))
	t.Run("refuses a bad authorize request and persists no code or consent", func(t *testing.T) { o.authorizeRefusals(t, clientID) })
	t.Run("refuses an unknown client on the error page", func(t *testing.T) {
		location := o.authorizeLocation(t, authorizeParams{clientID: "unknown-" + uuid.NewString()}, o.w.A.Cookies[harness.RoleMember])
		harness.Equal(t, "path", location.Path, "/api/auth/error")
		harness.Equal(t, "error", location.Query().Get("error"), "invalid_client")
	})
	t.Run("sends a user with no session to the login page", func(t *testing.T) {
		harness.Equal(t, "path", o.authorizeLocation(t, authorizeParams{clientID: clientID}, "").Path, "/login")
	})
}

func (o *oauthSuite) authorizeRefusals(t *testing.T, clientID string) {
	refusals := []struct {
		name   string
		params authorizeParams
		// path is where the refusal goes; empty is the redirect address of the client.
		path  string
		error string
	}{
		{"a redirect address the client did not register", authorizeParams{redirectURI: "http://127.0.0.1:1/other"}, "/api/auth/error", "invalid_redirect"},
		{"no PKCE challenge", authorizeParams{noChallenge: true}, "", "invalid_request"},
		{"a scope the client does not have", authorizeParams{scope: "mcp admin"}, "", "invalid_scope"},
		{"a resource that is not registered", authorizeParams{resource: "https://unknown.example.com/api"}, "", "invalid_target"},
	}
	for _, row := range refusals {
		t.Run(row.name, func(t *testing.T) {
			userID := o.w.A.UserIDs[harness.RoleMember]
			before := harness.SnapshotTenant(t, o.w.A.Tenant.TenantID)
			row.params.clientID = clientID
			o.assertAuthorizeRefused(t, row.params, o.w.A.Cookies[harness.RoleMember], row.path, row.error)
			harness.Equal(t, "codes", codeRows(t, userID, clientID), 0)
			harness.Equal(t, "consents", len(consentRows(t, userID, clientID)), 0)
			harness.AssertUnchanged(t, o.w.A.Tenant.TenantID, before)
		})
	}
}

// assertAuthorizeRefused requires that the authorize request is refused with the error, at path; an empty path is the
// redirect address of the client.
func (o *oauthSuite) assertAuthorizeRefused(t *testing.T, p authorizeParams, cookie, path, want string) {
	t.Helper()
	location := o.authorizeLocation(t, p, cookie)
	if path != "" {
		harness.Equal(t, "path", location.Path, path)
	} else {
		harness.Equal(t, "redirect", location.Scheme+"://"+location.Host+location.Path, cmp.Or(p.redirectURI, redirectURI))
	}
	harness.Equal(t, "error", location.Query().Get("error"), want)
}
