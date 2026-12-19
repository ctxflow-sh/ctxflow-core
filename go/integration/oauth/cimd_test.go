//go:build integration

package oauth

import (
	"net/http"
	"net/url"
	"testing"

	"github.com/google/uuid"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

func (o *oauthSuite) cimd(t *testing.T) {
	t.Run("registers on first use, shows the host of its client_id, and flags a redirect outside that origin without blocking it", o.cimdFirstUse)
	t.Run("refuses a client_id URL that publishes no metadata document as 400 invalid_client", o.cimdMissingDocument)
}

func (o *oauthSuite) cimdFirstUse(t *testing.T) {
	bound := "https://cimd.example.com/" + uuid.NewString() + ".json"
	unbound := "https://cimd.example.com/" + uuid.NewString() + ".json"
	o.publishCIMD(t, bound, []string{redirectURI, "https://cimd.example.com/callback"})
	o.publishCIMD(t, unbound, []string{"https://claude.ai/api/mcp/auth_callback"})
	cookie := o.w.A.Cookies[harness.RoleAdmin]

	harness.Equal(t, "client before first use", clientExists(t, bound), false)
	harness.Equal(t, "bound client", o.authorizeLocation(t, authorizeParams{clientID: bound}, cookie).Path, "/oauth/consent")
	location := o.authorizeLocation(t, authorizeParams{clientID: unbound, redirectURI: "https://claude.ai/api/mcp/auth_callback"}, cookie)
	harness.Equal(t, "unbound client", location.Path, "/oauth/consent")
	rows := harness.Rows[struct {
		ClientID          string  `db:"client_id"`
		ClientDiscoveryID *string `db:"client_discovery_id"`
	}](t, `select client_id, client_discovery_id from oauth_client where client_id = any($1)`, []string{bound, unbound})
	harness.Equal(t, "registered clients", len(rows), 2)
	for _, row := range rows {
		harness.Equal(t, "discovery of "+row.ClientID, row.ClientDiscoveryID, harness.Ptr("cimd"))
	}

	read := func(clientID, redirect string) consentClient {
		return harness.OK[consentClient](t, harness.Get(t, o.s, harness.Credential{Cookie: cookie}, consentClientPath(clientID, redirect)))
	}
	b := read(bound, "")
	harness.Equal(t, "bound client", [6]any{b.Origin, b.Host, b.RedirectsBound, b.RedirectURIRegistered, b.Name},
		[6]any{"cimd", harness.Ptr("cimd.example.com"), true, true, "CIMD app"})
	u := read(unbound, "")
	harness.Equal(t, "unbound client", [3]any{u.Origin, u.Host, u.RedirectsBound}, [3]any{"cimd", harness.Ptr("cimd.example.com"), false})
	harness.Equal(t, "unregistered redirect", read(bound, "http://127.0.0.1:1/unregistered").RedirectURIRegistered, false)

	// The client completes the flow and its token works on the MCP endpoint.
	tokens := o.connect(t, bound, cookie)
	harness.Equal(t, "tools", len(harness.ListTools(t, o.s, tokens.AccessToken)), toolCount)
}

func (o *oauthSuite) cimdMissingDocument(t *testing.T) {
	missing := "https://cimd.example.com/" + uuid.NewString() + "-missing.json"
	query := url.Values{
		"response_type": {"code"}, "client_id": {missing}, "redirect_uri": {redirectURI}, "scope": {"mcp"},
		"code_challenge": {newPKCE().challenge}, "code_challenge_method": {"S256"}, "resource": {o.mcpResource()},
	}
	r := o.getAuthorize(t, query, o.w.A.Cookies[harness.RoleAdmin])
	assertOAuthError(t, r, http.StatusBadRequest, "invalid_client")
	harness.Equal(t, "client stored", clientExists(t, missing), false)
}
