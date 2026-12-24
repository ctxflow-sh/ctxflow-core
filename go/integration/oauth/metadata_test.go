//go:build integration

package oauth

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

const (
	authServerDocument = "/.well-known/oauth-authorization-server"
	resourceDocument   = "/.well-known/oauth-protected-resource"
)

// authServerMetadata is the authorization server metadata document (RFC 8414).
type authServerMetadata struct {
	Issuer                        string   `json:"issuer"`
	AuthorizationEndpoint         string   `json:"authorization_endpoint"`
	TokenEndpoint                 string   `json:"token_endpoint"`
	RevocationEndpoint            string   `json:"revocation_endpoint"`
	RegistrationEndpoint          string   `json:"registration_endpoint"`
	CodeChallengeMethodsSupported []string `json:"code_challenge_methods_supported"`
	GrantTypesSupported           []string `json:"grant_types_supported"`
	ScopesSupported               []string `json:"scopes_supported"`
}

func (o *oauthSuite) metadata(t *testing.T) {
	t.Run("serves the authorization server metadata with its endpoints and a 5 minute cache", o.authServerDocument)
	t.Run("serves the protected resource metadata with a 5 minute cache", func(t *testing.T) {
		r := harness.Raw(t, o.s, http.MethodGet, resourceDocument+harness.MCPPath, nil, nil).RequireStatus(t, http.StatusOK)
		harness.Equal(t, "Cache-Control", r.Header.Get("Cache-Control"), "public, max-age=300")
	})
	documents := []string{authServerDocument, resourceDocument}
	t.Run("HEAD is 200, other methods 405 with Allow", func(t *testing.T) {
		for _, path := range documents {
			t.Run(documentName(path), func(t *testing.T) { o.documentMethods(t, path) })
		}
	})
	t.Run("unknown-path is 404", func(t *testing.T) {
		for _, path := range documents {
			t.Run(documentName(path), func(t *testing.T) {
				harness.Equal(t, "status", harness.Raw(t, o.s, http.MethodGet, path+"/unknown-path", nil, nil).Status, http.StatusNotFound)
			})
		}
	})
	t.Run("with CTXFLOW_OAUTH=off: the documents are 404, a 401 of MCP or of the REST API has no resource_metadata, DCR is closed", o.oauthOff)
	t.Run("with CTXFLOW_OAUTH_DCR=off: the registration endpoint is closed and not advertised", o.dcrOff)
}

func (o *oauthSuite) authServerDocument(t *testing.T) {
	r := harness.Raw(t, o.s, http.MethodGet, authServerDocument, nil, nil).RequireStatus(t, http.StatusOK)
	harness.Equal(t, "Cache-Control", r.Header.Get("Cache-Control"), "public, max-age=300")
	doc := harness.Decode[authServerMetadata](t, r)
	base := o.s.BaseURL
	harness.Equal(t, "issuer", doc.Issuer, base+"/api/auth")
	harness.Equal(t, "authorization_endpoint", doc.AuthorizationEndpoint, base+"/api/auth/oauth2/authorize")
	harness.Equal(t, "token_endpoint", doc.TokenEndpoint, base+"/api/auth/oauth2/token")
	harness.Equal(t, "revocation_endpoint", doc.RevocationEndpoint, base+"/api/auth/oauth2/revoke")
	harness.Equal(t, "code_challenge_methods_supported", doc.CodeChallengeMethodsSupported, []string{"S256"})
	for _, grant := range []string{"authorization_code", "refresh_token"} {
		if !slices.Contains(doc.GrantTypesSupported, grant) {
			t.Errorf("grant_types_supported %v lacks %s", doc.GrantTypesSupported, grant)
		}
	}
	// Exact: a client may ask for everything listed here, so the scope of the REST API is not in it.
	harness.Equal(t, "scopes_supported", doc.ScopesSupported, []string{"mcp", "offline_access"})
}

func (o *oauthSuite) documentMethods(t *testing.T, path string) {
	harness.Equal(t, "HEAD", harness.Raw(t, o.s, http.MethodHead, path, nil, nil).Status, http.StatusOK)
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete} {
		r := harness.Raw(t, o.s, method, path, nil, nil)
		harness.Equal(t, method+" status", r.Status, http.StatusMethodNotAllowed)
		harness.Equal(t, method+" Allow", r.Header.Get("Allow"), "GET, HEAD")
	}
}

func (o *oauthSuite) oauthOff(t *testing.T) {
	for _, path := range []string{authServerDocument, resourceDocument, resourceDocument + harness.MCPPath, resourceDocument + "/api/v1"} {
		harness.Equal(t, path, harness.Raw(t, o.off, http.MethodGet, path, nil, nil).Status, http.StatusNotFound)
	}
	headers := map[string]string{
		"Content-Type": "application/json", "Accept": "application/json, text/event-stream", "Authorization": "Bearer aaa.bbb.ccc",
	}
	body := harness.JSON(t, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"})
	r := harness.Raw(t, o.off, http.MethodPost, harness.MCPPath, headers, []byte(body))
	harness.Equal(t, "JWT-shaped bearer", r.Status, http.StatusUnauthorized)
	if challenge := r.Header.Get("WWW-Authenticate"); strings.Contains(challenge, "resource_metadata") {
		t.Errorf("WWW-Authenticate points to OAuth: %s", challenge)
	}
	o.assertOffChallenges(t)
	closed := register(t, o.off, map[string]any{"redirect_uris": []string{redirectURI}})
	harness.Equal(t, "registration", closed.Status, http.StatusNotFound)
}

// assertOffChallenges requires the 401 of the REST API with OAuth off: a bare Bearer challenge to no credential and to a
// dead key, and no resource_metadata to a JWT.
func (o *oauthSuite) assertOffChallenges(t *testing.T) {
	t.Helper()
	export := harness.ProjectsPath + "/" + o.w.A.Tenant.ProjectID + "/export"
	for _, path := range []string{harness.ProjectsPath, export, "/api/v1/account/oauth-consents"} {
		for _, authorization := range []string{"", "Bearer ctxs_unknown", "Bearer aaa.bbb.ccc"} {
			headers := map[string]string{}
			if authorization != "" {
				headers["Authorization"] = authorization
			}
			r := harness.Raw(t, o.off, http.MethodGet, path, headers, nil)
			harness.AssertCode(t, r, http.StatusUnauthorized, "UNAUTHORIZED")
			if authorization != "Bearer aaa.bbb.ccc" {
				harness.AssertBearerChallenge(t, r, map[string]string{})
				continue
			}
			params, ok := harness.BearerChallenge(r.Header.Get("WWW-Authenticate"))
			harness.Equal(t, "Bearer challenge", ok, true)
			harness.Equal(t, "resource_metadata", params["resource_metadata"], "")
		}
	}
}

func (o *oauthSuite) dcrOff(t *testing.T) {
	doc := harness.Raw(t, o.noDCR, http.MethodGet, authServerDocument, nil, nil).RequireStatus(t, http.StatusOK).Map(t)
	if _, advertised := doc["registration_endpoint"]; advertised {
		t.Errorf("the registration endpoint is advertised: %v", doc["registration_endpoint"])
	}
	marker := "closed-" + uuid.NewString()
	r := register(t, o.noDCR, map[string]any{"client_name": marker, "redirect_uris": []string{redirectURI}})
	harness.Equal(t, "registration", r.Status, http.StatusNotFound)
	harness.Equal(t, "stored clients", harness.One[int](t, `select count(*)::int from oauth_client where name = $1`, marker), 0)
}

// documentName is the subtest name of a well-known document: the path without its directory.
func documentName(path string) string { return strings.TrimPrefix(path, "/.well-known/") }
