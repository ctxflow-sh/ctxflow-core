//go:build integration

package demoagent

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// sessionBody is the answer of the session route.
type sessionBody struct {
	ProjectID     string `json:"projectId"`
	EnvironmentID string `json:"environmentId"`
	EmbedURL      string `json:"embedUrl"`
	Token         string `json:"token"`
	Origin        string `json:"origin"`
	ExpiresAt     string `json:"expiresAt"`
}

// ingestKeyRow and readKeyRow are the keys the session mints, as the database holds them.
type (
	ingestKeyRow struct {
		ID        string  `db:"id"`
		Name      string  `db:"name"`
		Hash      string  `db:"hash"`
		CreatedBy *string `db:"created_by"`
	}
	readKeyRow struct {
		ID        string    `db:"id"`
		Enabled   bool      `db:"enabled"`
		Metadata  string    `db:"metadata"`
		ExpiresAt time.Time `db:"expires_at"`
	}
	// serviceKey is a service key of the organization, as the API lists it.
	serviceKey struct {
		Name      string  `json:"name"`
		ProjectID *string `json:"projectId"`
		RevokedAt *string `json:"revokedAt"`
	}
)

// demoRows are the demo project of an organization and its development environment.
type demoRows struct{ projectID, devID string }

func demoOf(t *testing.T, tenantID string) demoRows {
	t.Helper()
	projectID := harness.One[string](t, `select id from project where tenant_id = $1 and kind = 'demo'`, tenantID)
	return demoRows{projectID, harness.One[string](t, `select id from environment where project_id = $1 and slug = 'dev'`, projectID)}
}

func (f *suite) session(t *testing.T) {
	// Each case runs alone: the demo project of organization A is made here, not by an earlier case.
	harness.OK[createdBody](t, harness.API(t, f.on, f.w.A.As(harness.RoleOwner), http.MethodPost, createPath, map[string]any{}))

	t.Run("walks the keys the service asks for: both, then the read key only, then none", f.walkKeys)
	f.denied(t, sessionPath, ", and the service is not called", []deniedRow{
		{"cookie:viewer", 403, "FORBIDDEN"},
		{"service-key:admin", 403, "FORBIDDEN"},
		{"personal-token:owner", 403, "FORBIDDEN"},
		{"ingest-key", 401, "UNAUTHORIZED"},
	}, true)
	t.Run("answers 404 NOT_FOUND when the organization has no demo project, and writes nothing", f.noDemoProject)
	t.Run("answers 404 NOT_FOUND when the demo agent is off, cannot chat, or is down, and writes nothing", f.serviceOff)
	for _, c := range []struct {
		name string
		mode stubMode
	}{
		{"answers the read of the project with a 500", "get-500"},
		{"drops the connection on the read of the project", "get-drop"},
		{"answers the registration with a 500", "put-500"},
		{"drops the connection on the registration", "put-drop"},
	} {
		t.Run("answers 503 UNAVAILABLE and persists nothing when the service "+c.name, func(t *testing.T) { f.serviceFails(t, c.mode) })
	}
	t.Run("answers 409 NO_ACTIVE_ORGANIZATION to a session without an active organization", f.noActiveOrganization)
	t.Run("answers 401 UNAUTHORIZED without credentials", f.anonymous)
}

// registered is the last registration the stub received, validated.
func (f *suite) registered(t *testing.T) registration {
	t.Helper()
	var puts []stubCall
	for _, c := range f.stub.received() {
		if c.Method == http.MethodPut {
			puts = append(puts, c)
		}
	}
	harness.First(t, puts, "registrations")
	return parseRegistration(t, puts[len(puts)-1].Body)
}

// ingestKeys lists the ingest keys of an environment, oldest first.
func ingestKeys(t *testing.T, environmentID string) []ingestKeyRow {
	t.Helper()
	return harness.Rows[ingestKeyRow](t, `select id, name, hash, created_by from api_key where environment_id = $1 order by created_at`, environmentID)
}

// readKeys lists the read keys the session minted for a tenant, oldest first.
func readKeys(t *testing.T, tenantID string) []readKeyRow {
	t.Helper()
	return harness.Rows[readKeyRow](t, `select id, enabled, metadata, expires_at from apikey
		where reference_id = $1 and config_id = 'service' and name = 'demo-agent-read' order by created_at`, tenantID)
}

// openSession calls the session route as cred and requires a session.
func (f *suite) openSession(t *testing.T, cred harness.Credential) sessionBody {
	t.Helper()
	return harness.OK[sessionBody](t, harness.API(t, f.on, cred, http.MethodPost, sessionPath, map[string]any{}))
}

// projectIDs lists the ids of the projects that cred sees.
func (f *suite) projectIDs(t *testing.T, cred harness.Credential) []string {
	t.Helper()
	return harness.Pluck(harness.OK[[]harness.Project](t, harness.Get(t, f.on, cred, harness.ProjectsPath)), func(p harness.Project) string { return p.ID })
}

func (f *suite) walkKeys(t *testing.T) {
	a := f.w.A
	d := demoOf(t, a.Tenant.TenantID)
	beforeB := harness.SnapshotTenant(t, f.w.B.Tenant.TenantID)

	// 1. The service holds nothing: it needs an ingest key and a read key.
	f.stub.set(true, true, "ok")
	f.stub.reset()
	beforeIngest := ingestKeys(t, d.devID)
	session := f.openSession(t, a.As(harness.RoleMember))
	harness.Equal(t, "session", [3]string{session.ProjectID, session.EnvironmentID, session.Origin}, [3]string{d.projectID, d.devID, f.stub.URL})
	harness.Equal(t, "embed url", session.EmbedURL, f.stub.URL+"/embed?t="+url.QueryEscape(session.Token))
	claims, err := verifyEmbedToken(session.Token, sharedKey, f.stub.URL, time.Now().Unix())
	if err != nil {
		t.Fatalf("the token is not valid: %v", err)
	}
	harness.Equal(t, "claims", [4]string{claims.Sub, claims.Tid, claims.Pid, claims.Eid},
		[4]string{a.UserIDs[harness.RoleMember], a.Tenant.TenantID, d.projectID, d.devID})
	if claims.Exp-claims.Iat > embedTokenMaxSeconds {
		t.Errorf("the token lives %d s, at most %d", claims.Exp-claims.Iat, embedTokenMaxSeconds)
	}
	harness.AssertISO(t, "expiresAt", session.ExpiresAt, time.Unix(claims.Exp, 0))

	// The calls to the service, in order, all with the shared secret.
	harness.Equal(t, "calls", f.stub.projectCalls(), []string{"GET /v1/projects/{projectId}", "PUT /v1/projects/{projectId}"})
	for _, call := range f.stub.received() {
		harness.Equal(t, "authorization", call.Authorization, "Bearer "+sharedKey)
	}
	first := f.registered(t)
	harness.Equal(t, "registration", [3]string{first.TenantID, first.EnvironmentID, first.OTLPEndpoint},
		[3]string{a.Tenant.TenantID, d.devID, f.on.BaseURL + "/v1/traces"})
	ingestKey := harness.Deref(t, first.IngestKey, "ingest key")
	read := harness.Deref(t, first.ReadAccess, "read access")

	// Persisted: one ingest key named demo-agent, one viewer read key limited to the demo project.
	afterIngest := ingestKeys(t, d.devID)
	harness.Equal(t, "ingest keys", len(afterIngest), len(beforeIngest)+1)
	memberID := a.UserIDs[harness.RoleMember]
	hash := sha256.Sum256([]byte(ingestKey))
	newKey := harness.Find(t, afterIngest, "the new ingest key", func(k ingestKeyRow) bool {
		return !slices.ContainsFunc(beforeIngest, func(b ingestKeyRow) bool { return b.ID == k.ID })
	})
	harness.Equal(t, "the new ingest key", newKey,
		ingestKeyRow{ID: newKey.ID, Name: "demo-agent", Hash: hex.EncodeToString(hash[:]), CreatedBy: &memberID})
	reads1 := readKeys(t, a.Tenant.TenantID)
	read1 := harness.Only(t, reads1, "read keys")
	if !read1.Enabled {
		t.Error("the read key is not enabled")
	}
	var metadata map[string]string
	harness.DecodeJSON(t, read1.Metadata, &metadata)
	harness.Equal(t, "read key metadata", metadata, map[string]string{"role": "viewer", "projectId": d.projectID, "createdBy": a.UserIDs[harness.RoleMember]})
	harness.AssertISO(t, "read key expiry", read.ExpiresAt, read1.ExpiresAt)
	// The keys the service got work.
	harness.Equal(t, "ingest with the new key", harness.PostEmptyExport(t, f.on, ingestKey), http.StatusOK)
	readCredential := harness.Bearer(read.Key)
	harness.Equal(t, "projects of the read key", f.projectIDs(t, readCredential), []string{d.projectID})
	harness.AssertCode(t, harness.API(t, f.on, readCredential, http.MethodPost, harness.ProjectsPath, map[string]any{"name": "x"}), http.StatusForbidden, "FORBIDDEN")
	// Read back.
	listed := harness.OK[[]struct{ Name string }](t, harness.Get(t, f.on, a.As(harness.RoleOwner), harness.ProjectsPath+"/"+d.projectID+"/environments/"+d.devID+"/api-keys"))
	harness.AssertHas(t, "api keys", harness.Pluck(listed, func(k struct{ Name string }) string { return k.Name }), "demo-agent")

	// 2. The service keeps its ingest key but needs a new read key: the old one is revoked.
	f.stub.set(false, true, "ok")
	f.stub.reset()
	f.openSession(t, a.As(harness.RoleAdmin))
	second := f.registered(t)
	if second.IngestKey != nil {
		t.Error("the registration carries an ingest key")
	}
	secondRead := harness.Deref(t, second.ReadAccess, "read access")
	harness.Equal(t, "ingest keys", ingestKeys(t, d.devID), afterIngest)
	reads2 := readKeys(t, a.Tenant.TenantID)
	harness.Equal(t, "read keys enabled", harness.Pluck(reads2, func(k readKeyRow) bool { return k.Enabled }), []bool{false, true})
	harness.Equal(t, "the old read key", harness.First(t, reads2, "read keys").ID, read1.ID)
	harness.AssertCode(t, harness.API(t, f.on, readCredential, http.MethodGet, harness.ProjectsPath, nil), http.StatusUnauthorized, "UNAUTHORIZED")
	harness.Equal(t, "projects of the new read key", len(f.projectIDs(t, harness.Bearer(secondRead.Key))), 1)
	keys := harness.OK[[]serviceKey](t, harness.Get(t, f.on, a.As(harness.RoleOwner), "/api/v1/organization/service-keys"))
	demoKeys := harness.Select(keys, func(k serviceKey) bool { return k.Name == "demo-agent-read" })
	harness.Equal(t, "projects of the read keys", harness.Pluck(demoKeys, func(k serviceKey) string { return harness.Deref(t, k.ProjectID, "projectId") }),
		[]string{d.projectID, d.projectID})
	harness.Equal(t, "active read keys", len(harness.Select(demoKeys, func(k serviceKey) bool { return k.RevokedAt == nil })), 1)

	// 3. The service holds both: nothing is minted, nothing changes in the database.
	f.stub.set(false, false, "ok")
	f.stub.reset()
	before3 := harness.SnapshotTenant(t, a.Tenant.TenantID)
	res3 := f.openSession(t, a.As(harness.RoleOwner))
	// The contract does not say whether the registration is sent when nothing was minted: when it is, it carries no key.
	for _, call := range f.stub.received() {
		if call.Method == http.MethodPut {
			body := parseRegistration(t, call.Body)
			if body.IngestKey != nil || body.ReadAccess != nil {
				t.Errorf("a registration with nothing to mint carries a key: %s", call.Body)
			}
		}
	}
	harness.AssertUnchanged(t, a.Tenant.TenantID, before3)
	if res3.Token == session.Token {
		t.Error("the second session has the same token as the first")
	}
	harness.AssertUnchanged(t, f.w.B.Tenant.TenantID, beforeB)
}

func (f *suite) noDemoProject(t *testing.T) {
	tenant, owner := freshOrg(t, "demo-none")
	before := harness.SnapshotTenant(t, tenant.TenantID)
	f.stub.reset()
	harness.AssertCode(t, harness.API(t, f.on, owner, http.MethodPost, sessionPath, map[string]any{}), http.StatusNotFound, "NOT_FOUND")
	harness.Equal(t, "calls to the service", f.stub.projectCalls(), []string{})
	harness.AssertUnchanged(t, tenant.TenantID, before)
}

func (f *suite) serviceOff(t *testing.T) {
	noChat := startStub(t, false)
	withoutKeys := serverFor(t, noChat.URL, sharedKey)
	down := serverFor(t, "http://127.0.0.1:"+strconv.Itoa(harness.ClosedPort(t)), sharedKey)
	before := harness.SnapshotWorld(t, f.w)
	for _, server := range []*harness.Server{f.off, withoutKeys, down} {
		harness.AssertCode(t, harness.API(t, server, f.w.A.As(harness.RoleOwner), http.MethodPost, sessionPath, map[string]any{}), http.StatusNotFound, "NOT_FOUND")
	}
	harness.Equal(t, "calls to the service", noChat.projectCalls(), []string{})
	before.AssertUnchanged(t, f.w)
}

// serviceFails checks a service that fails after its health check: the answer is 503 UNAVAILABLE and nothing is persisted.
func (f *suite) serviceFails(t *testing.T, mode stubMode) {
	a := f.w.A
	f.stub.set(true, true, mode)
	t.Cleanup(func() { f.stub.set(true, true, "ok") })
	before := harness.SnapshotWorld(t, f.w)
	type keyRow struct {
		ID        string     `db:"id"`
		RevokedAt *time.Time `db:"revoked_at"`
	}
	type readRow struct {
		ID      string `db:"id"`
		Enabled bool   `db:"enabled"`
	}
	keysBefore := harness.Rows[keyRow](t, `select id, revoked_at from api_key where tenant_id = $1 order by id`, a.Tenant.TenantID)
	readsBefore := harness.Rows[readRow](t, `select id, enabled from apikey where reference_id = $1 order by id`, a.Tenant.TenantID)
	harness.AssertCode(t, harness.API(t, f.on, a.As(harness.RoleOwner), http.MethodPost, sessionPath, map[string]any{}), http.StatusServiceUnavailable, "UNAVAILABLE")
	harness.Equal(t, "ingest keys", harness.Rows[keyRow](t, `select id, revoked_at from api_key where tenant_id = $1 order by id`, a.Tenant.TenantID), keysBefore)
	harness.Equal(t, "read keys", harness.Rows[readRow](t, `select id, enabled from apikey where reference_id = $1 order by id`, a.Tenant.TenantID), readsBefore)
	before.AssertUnchanged(t, f.w)
}

func (f *suite) noActiveOrganization(t *testing.T) {
	user := harness.SeedUser(t)
	f.stub.reset()
	for _, path := range []string{createPath, sessionPath} {
		harness.AssertCode(t, harness.API(t, f.on, harness.Credential{Cookie: user.Cookie}, http.MethodPost, path, map[string]any{}), http.StatusConflict, "NO_ACTIVE_ORGANIZATION")
	}
	harness.Equal(t, "calls to the service", f.stub.projectCalls(), []string{})
}

func (f *suite) anonymous(t *testing.T) {
	for _, path := range []string{createPath, sessionPath} {
		before := harness.SnapshotWorld(t, f.w)
		// A write with no credential, from a browser of the same origin.
		harness.AssertCode(t, harness.API(t, f.on, harness.Anonymous, http.MethodPost, path, map[string]any{}), http.StatusUnauthorized, "UNAUTHORIZED")
		before.AssertUnchanged(t, f.w)
	}
}
