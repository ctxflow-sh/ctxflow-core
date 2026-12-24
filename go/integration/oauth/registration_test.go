//go:build integration

package oauth

import (
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// consentClient is the answer of GET /api/v1/oauth/consent-client.
type consentClient struct {
	ClientID              string `json:"clientId"`
	Name                  string
	Origin                string
	Host                  *string
	RedirectsBound        bool
	RedirectURIRegistered bool `json:"redirectUriRegistered"`
	Organizations         []struct{ ID, Name, Role string }
}

// consentClientPath is the route of the consent screen to read a client; redirect "" leaves the parameter out.
func consentClientPath(clientID, redirect string) string {
	query := url.Values{"clientId": {clientID}}
	if redirect != "" {
		query.Set("redirectUri", redirect)
	}
	return "/api/v1/oauth/consent-client?" + query.Encode()
}

// clientRow is the columns of oauth_client a registration decides.
type clientRow struct {
	ClientSecret            *string    `db:"client_secret"`
	TokenEndpointAuthMethod *string    `db:"token_endpoint_auth_method"`
	GrantTypes              []string   `db:"grant_types"`
	ResponseTypes           []string   `db:"response_types"`
	RedirectURIs            []string   `db:"redirect_uris"`
	Scopes                  []string   `db:"scopes"`
	RequirePKCE             *bool      `db:"require_pkce"`
	ClientDiscoveryID       *string    `db:"client_discovery_id"`
	Metadata                *string    `db:"metadata"`
	Disabled                *bool      `db:"disabled"`
	Name                    *string    `db:"name"`
	CreatedAt               *time.Time `db:"created_at"`
}

func (o *oauthSuite) registration(t *testing.T) {
	t.Run("lifecycle: registers a public client, stores it as given and reads it back on the consent screen", o.registrationLifecycle)
	t.Run("refuses a bad registration with 400 and stores no client", o.registrationRefused)
}

func (o *oauthSuite) registrationLifecycle(t *testing.T) {
	name := "dcr-" + uuid.NewString()
	redirects := []string{redirectURI, "https://claude.ai/api/mcp/auth_callback"}
	r := register(t, o.s, map[string]any{
		"client_name": name, "redirect_uris": redirects, "token_endpoint_auth_method": "none",
		"grant_types": []string{"authorization_code", "refresh_token"}, "response_types": []string{"code"},
		// A client cannot claim to be a CLI client: `metadata` is dropped.
		"metadata": map[string]any{"registration": "cli"},
	}).RequireStatus(t, http.StatusCreated)
	body := r.Map(t)
	clientID, _ := body["client_id"].(string)
	if clientID == "" {
		t.Fatalf("no client_id in %s", r.Body)
	}
	harness.Equal(t, "token_endpoint_auth_method", body["token_endpoint_auth_method"], any("none"))
	harness.Equal(t, "scope", body["scope"], any("mcp offline_access"))
	if _, leaked := body["client_secret"]; leaked {
		t.Error("the answer holds a client_secret")
	}

	row := harness.One[clientRow](t, `select client_secret, token_endpoint_auth_method, grant_types, response_types, redirect_uris,
		scopes, require_pkce, client_discovery_id, metadata, disabled, name, created_at from oauth_client where client_id = $1`, clientID)
	harness.Equal(t, "client_secret", row.ClientSecret, (*string)(nil))
	harness.Equal(t, "stored auth method", row.TokenEndpointAuthMethod, new("none"))
	harness.Equal(t, "grant_types", row.GrantTypes, []string{"authorization_code", "refresh_token"})
	harness.Equal(t, "response_types", row.ResponseTypes, []string{"code"})
	harness.Equal(t, "redirect_uris", row.RedirectURIs, redirects)
	harness.Equal(t, "scopes", row.Scopes, []string{"mcp", "offline_access"})
	harness.Equal(t, "require_pkce", row.RequirePKCE, (*bool)(nil))
	harness.Equal(t, "client_discovery_id", row.ClientDiscoveryID, (*string)(nil))
	harness.Equal(t, "disabled", row.Disabled, new(false))
	harness.Equal(t, "name", row.Name, &name)
	harness.Equal(t, "metadata", row.Metadata, (*string)(nil))
	if row.CreatedAt == nil {
		t.Error("created_at is null")
	}
	harness.Equal(t, "resource links", harness.One[int](t,
		`select count(*)::int from oauth_client_resource where client_id = $1 and resource_id = $2`, clientID, o.mcpResource()), 1)
	// No consent and no token exist yet.
	harness.Equal(t, "grants", harness.One[int](t, `select (select count(*) from oauth_consent where client_id = $1)::int
		+ (select count(*) from oauth_refresh_token where client_id = $1)::int`, clientID), 0)

	// Read back through the consent screen.
	read := harness.OK[consentClient](t, harness.Get(t, o.s, o.w.A.As(harness.RoleOwner), consentClientPath(clientID, "")))
	harness.Equal(t, "consent client", [5]any{read.ClientID, read.Name, read.Origin, read.Host, read.RedirectsBound},
		[5]any{clientID, name, "dcr", (*string)(nil), true})
}

func (o *oauthSuite) registrationRefused(t *testing.T) {
	sixAddresses := make([]string, 6)
	for i := range sixAddresses {
		sixAddresses[i] = fmt.Sprintf("http://127.0.0.1:%d/cb", 9000+i)
	}
	refused := []struct {
		name  string
		body  map[string]any
		error string
	}{
		{"no redirect address", map[string]any{"redirect_uris": []string{}}, "invalid_redirect_uri"},
		{"six redirect addresses", map[string]any{"redirect_uris": sixAddresses}, "invalid_redirect_uri"},
		{"a redirect address with a fragment", map[string]any{"redirect_uris": []string{"http://127.0.0.1:8123/cb#frag"}}, "invalid_redirect_uri"},
		{"a redirect address with credentials", map[string]any{"redirect_uris": []string{"https://user:pw@claude.ai/cb"}}, "invalid_redirect_uri"},
		{"plain http on a host that is not loopback", map[string]any{"redirect_uris": []string{"http://claude.ai/cb"}}, "invalid_redirect_uri"},
		{"https on an allowed host at a non-default port", map[string]any{"redirect_uris": []string{"https://claude.ai:8443/cb"}}, "invalid_redirect_uri"},
		{"a grant type the server does not allow", map[string]any{"redirect_uris": []string{redirectURI}, "grant_types": []string{"password"}}, "invalid_client_metadata"},
		{"key material (jwks)", map[string]any{"redirect_uris": []string{redirectURI}, "jwks": map[string]any{"keys": []any{}}}, "invalid_client_metadata"},
		{"a confidential client", map[string]any{"redirect_uris": []string{redirectURI}, "token_endpoint_auth_method": "client_secret_post"}, "invalid_client_metadata"},
	}
	for _, row := range refused {
		t.Run(row.name, func(t *testing.T) {
			o.assertRegistrationRefused(t, row.body, row.error)
		})
	}
}

// assertRegistrationRefused registers body under a new client name and requires 400 with the error and no stored client.
func (o *oauthSuite) assertRegistrationRefused(t *testing.T, body map[string]any, want string) {
	t.Helper()
	marker := "refused-" + uuid.NewString()
	full := map[string]any{"client_name": marker}
	maps.Copy(full, body)
	assertOAuthError(t, register(t, o.s, full), http.StatusBadRequest, want)
	harness.Equal(t, "stored clients", harness.One[int](t, `select count(*)::int from oauth_client where name = $1`, marker), 0)
}
