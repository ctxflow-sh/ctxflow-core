//go:build integration

// Package credentials tests the credentials of the management API: service keys and personal tokens (create, list,
// revoke, expiry, rate limit, role ceiling) and what a Bearer key may reach. Written from the API spec (go/openapi.json).
package credentials

import (
	"math"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

const (
	serviceKeysPath = "/api/v1/organization/service-keys"
	personalPath    = "/api/v1/account/personal-tokens"
	// rateLimit is the fixed limit of requests a key may make in a window (API_KEY_RATE_LIMIT).
	rateLimit = 600
)

// serviceKey is a service key as the API lists it (CredentialsServiceKey); the JSON names match the fields
// case-insensitively.
type serviceKey struct {
	ID, Name, Role, Start, CreatedAt                       string
	ProjectID, CreatedBy, ExpiresAt, LastUsedAt, RevokedAt *string
}

type createdServiceKey struct {
	serviceKey
	Secret string
}

// personalToken is a personal token as the API lists it (CredentialsPersonalToken).
type personalToken struct {
	ID, Name, OrganizationID, CreatedAt     string
	Start, ExpiresAt, LastUsedAt, RevokedAt *string
}

type createdPersonalToken struct {
	personalToken
	Secret string
}

type credSuite struct {
	s *harness.Server
	w *harness.World
}

func TestCredentials(t *testing.T) {
	s := harness.StartServer(t)
	cs := &credSuite{s: s, w: harness.SeedWorld(t, s)}
	t.Run("scope of a key", cs.scope)
	t.Run("authentication by key", cs.authentication)
	t.Run("CSRF and cookies", func(t *testing.T) {
		t.Run("exempts a write with a key and no cookie, and keeps it for a cookie", cs.csrf)
	})
	t.Run("ingest keys stay apart", cs.ingestKeysApart)
	t.Run("service key lifecycle", func(t *testing.T) {
		t.Run("walks create, use, rate limit, revoke and the use of a revoked key", cs.serviceKeyLifecycle)
		t.Run("removes an expired key on its next use and answers 401", cs.expiredServiceKey)
	})
	t.Run("personal token lifecycle", func(t *testing.T) {
		t.Run("walks create, use, revoke by the owner only, and the use of a revoked token", cs.personalTokenLifecycle)
		t.Run("removes an expired token on its next use and answers 401", cs.expiredPersonalToken)
		t.Run("lists only the tokens of the caller, never those of another user or organization", cs.personalTokenListing)
	})
	t.Run("rate limit on every route a key can reach", cs.rateLimitRoutes)
	t.Run("roles on the credential endpoints", cs.roleTables)
	t.Run("role ceiling of a service key", cs.roleCeiling)
	t.Run("expiry of a service key and of a personal token", cs.expiry)
	t.Run("invalid input of the credential endpoints", cs.invalidInput)
	t.Run("another organization's credentials", func(t *testing.T) {
		t.Run("lists only the service keys of the organization and revokes none of another one", cs.otherOrganization)
	})
}

func (cs *credSuite) owner() harness.Credential {
	return harness.Credential{Cookie: cs.w.A.Cookies[harness.RoleOwner]}
}

func (cs *credSuite) call(t *testing.T, cred harness.Credential, method, path string, body any) harness.Resp {
	t.Helper()
	return harness.API(t, cs.s, cred, method, path, body)
}

// withKey sends a request with Authorization: Bearer <secret> and nothing else (no cookie, no Origin).
func (cs *credSuite) withKey(t *testing.T, secret, method, path string, body any) harness.Resp {
	t.Helper()
	return cs.call(t, harness.Credential{Bearer: secret}, method, path, body)
}

func (cs *credSuite) get(t *testing.T, secret, path string) harness.Resp {
	t.Helper()
	return cs.withKey(t, secret, http.MethodGet, path, nil)
}

// tenantWithOwner is a tenant and the session of its owner, as every test that needs a tenant of its own starts.
func tenantWithOwner(t *testing.T, label string) (harness.Tenant, string) {
	t.Helper()
	tenant := harness.SeedTenant(t, label)
	return tenant, harness.SeedSession(t, tenant)
}

func (cs *credSuite) createServiceKey(t *testing.T, cookie string, body map[string]any) createdServiceKey {
	t.Helper()
	return harness.OK[createdServiceKey](t, cs.call(t, harness.Credential{Cookie: cookie}, http.MethodPost, serviceKeysPath, body))
}

func (cs *credSuite) createPersonalToken(t *testing.T, cookie string) createdPersonalToken {
	t.Helper()
	body := map[string]any{"name": "it", "expiresInDays": 30}
	return harness.OK[createdPersonalToken](t, cs.call(t, harness.Credential{Cookie: cookie}, http.MethodPost, personalPath, body))
}

// keepAnOwner seeds another owner, so that the organization may lose its first owner (the database keeps one owner).
func keepAnOwner(t *testing.T, tenant harness.Tenant) { harness.SeedSession(t, tenant) }

// seedSecondProject adds a second project, with one environment, to the tenant.
func seedSecondProject(t *testing.T, tenant harness.Tenant) (projectID, environmentID string) {
	t.Helper()
	projectID, environmentID = uuid.NewString(), "env-q-"+uuid.NewString()
	harness.Exec(t, `insert into project (id, tenant_id, name, slug) values ($1, $2, 'q', $3)`, projectID, tenant.TenantID, "q-"+projectID)
	harness.Exec(t, `insert into environment (id, tenant_id, project_id, name, slug) values ($1, $2, $3, 'prod', 'prod')`,
		environmentID, tenant.TenantID, projectID)
	return projectID, environmentID
}

// awaitWindowRoom waits for the next database minute when less than 2 s of this one remain, so that a rate-limit test
// does not straddle a window change.
func awaitWindowRoom(t *testing.T) {
	t.Helper()
	left := harness.One[float64](t, `select (60 - extract(epoch from now())::numeric % 60)::float8`)
	if left < 2 {
		time.Sleep(time.Duration((left + 0.2) * float64(time.Second)))
	}
}

// setRate puts the rate counters of a key at requests in the window that started windowsAgo minutes before this one,
// with prev requests in the one before it.
func setRate(t *testing.T, id string, requests, prev, windowsAgo int) {
	t.Helper()
	harness.Exec(t, `update apikey set request_count = $2, rate_prev_count = $3,
		rate_window_start = to_timestamp((floor(extract(epoch from now()) / 60) - $4::int) * 60) where id = $1`, id, requests, prev, windowsAgo)
}

// apikeyRow is the row of a service key or personal token.
func apikeyRow(t *testing.T, id string) harness.Doc { return harness.RowDoc(t, "apikey", id) }

// metadataOf is the JSON of the metadata column of a credential row.
func metadataOf(t *testing.T, row harness.Doc) map[string]any {
	t.Helper()
	var m map[string]any
	harness.DecodeJSON(t, row.Str(t, "metadata"), &m)
	return m
}

// assertDaysFromNow checks that expires_at is about days days from now (within two minutes).
func assertDaysFromNow(t *testing.T, row harness.Doc, days int) {
	t.Helper()
	if row.IsNull("expires_at") {
		t.Fatal("expires_at is NULL")
	}
	want := time.Now().Add(time.Duration(days) * 24 * time.Hour)
	if diff := row.Time(t, "expires_at").Sub(want); math.Abs(diff.Seconds()) > 120 {
		t.Errorf("expires_at is %s from %d days from now", diff, days)
	}
}

// serviceKeys lists the service keys of A as owner.
func (cs *credSuite) serviceKeys(t *testing.T) []serviceKey {
	t.Helper()
	return harness.OK[[]serviceKey](t, cs.call(t, cs.owner(), http.MethodGet, serviceKeysPath, nil))
}

func (cs *credSuite) personalTokens(t *testing.T, cookie string) []personalToken {
	t.Helper()
	return harness.OK[[]personalToken](t, cs.call(t, harness.Credential{Cookie: cookie}, http.MethodGet, personalPath, nil))
}
