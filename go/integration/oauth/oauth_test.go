//go:build integration

// Package oauth tests OAuth for MCP and for the REST API: the metadata documents (RFC 8414, RFC 9728), dynamic client registration
// (RFC 7591), authorize, consent with the organization choice, the token, refresh and revoke endpoints, CIMD clients,
// the consent screens (GET /api/v1/oauth/consent-client and the connected apps), the grant wipes on leaving an
// organization, the auth:sweep job, and the use of the access token on the MCP endpoint and on the REST API (the
// built-in client of the command line). Written from the API spec (go/openapi.json) and the RFCs.
package oauth

import (
	"testing"

	"github.com/google/uuid"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// clientPrefix is the 10.<prefix>.x.y block of the client addresses this package gives to the auth routes.
const clientPrefix = 7

// twoOrgUser is a user with a session in each of two organizations.
type twoOrgUser struct {
	userID string
	// cookieA and cookieB are the sessions with organization A and with organization B active.
	cookieA, cookieB string
}

type oauthSuite struct {
	// s trusts x-test-client-ip, so every call to the auth routes can come from a new address.
	s *harness.Server
	// off runs with CTXFLOW_OAUTH=off and noDCR with CTXFLOW_OAUTH_DCR=off.
	off, noDCR *harness.Server
	w          *harness.World
	both       twoOrgUser
}

func TestOAuth(t *testing.T) {
	o := &oauthSuite{
		s:     harness.StartServer(t, harness.WithEnv("CTXFLOW_TRUSTED_IP_HEADER", "x-test-client-ip")),
		off:   harness.StartServer(t, harness.WithEnv("CTXFLOW_OAUTH", "off")),
		noDCR: harness.StartServer(t, harness.WithEnv("CTXFLOW_OAUTH_DCR", "off")),
	}
	o.w = harness.SeedWorld(t, o.s)
	email := "two-org-" + uuid.NewString() + "@example.test"
	inA := harness.SeedMember(t, o.w.A.Tenant, harness.MemberOpts{Role: harness.RoleMember, Email: email})
	inB := harness.SeedMember(t, o.w.B.Tenant, harness.MemberOpts{Role: harness.RoleMember, Email: email})
	o.both = twoOrgUser{userID: inA.UserID, cookieA: inA.Cookie, cookieB: inB.Cookie}

	t.Run("OAuth metadata documents (RFC 8414, RFC 9728)", o.metadata)
	t.Run("dynamic client registration (RFC 7591)", o.registration)
	t.Run("authorize (GET /api/auth/oauth2/authorize)", o.authorize)
	t.Run("consent and token: the authorization code flow, side effects at each step", o.codeFlow)
	t.Run("refresh token grant: rotation, replay window and reuse", o.refresh)
	t.Run("revoke endpoint (RFC 7009)", o.revokeEndpoint)
	t.Run("CIMD clients (client_id is a URL)", o.cimd)
	t.Run("consent client read (GET /api/v1/oauth/consent-client)", o.consentClient)
	t.Run("connected apps: list and revoke (oauth.consents)", o.connectedApps)
	t.Run("grants and membership", func(t *testing.T) {
		t.Run("joining an organization again starts with no OAuth grant there: accepting an invitation wipes the old ones and leaves other organizations alone", o.rejoinWipes)
	})
	t.Run("auth:sweep", func(t *testing.T) {
		t.Run("deletes expired codes, refresh tokens expired over 7 days ago and idle self-registered clients, and keeps the rest, the idle built-in client included", o.sweep)
	})
	t.Run("tokens of other organizations", func(t *testing.T) {
		t.Run("a token carries one organization: the same user's token for org A never reads org B", o.tokenOrganization)
	})
	t.Run("MCP endpoint with an OAuth access token", o.endpoint)
	t.Run("REST API with an OAuth access token", o.restAPI)
}
