//go:build integration

package instance

import (
	"net/http"
	"slices"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// readsSuite is what the cases of TestReads share: the default server, the same build with the ingest check on and the
// sign-in terms configured, and a world with some ingested data.
type readsSuite struct {
	s, configured *harness.Server
	w             *harness.World
}

// pendingErasure is one item of GET .../end-users/erasures.
type pendingErasure struct {
	UserID      string  `json:"userId"`
	RequestedBy *string `json:"requestedBy"`
	RequestedAt string  `json:"requestedAt"`
	EraseAt     string  `json:"eraseAt"`
}

// TestReads checks the read routes that need no setup beyond the instance: health, ingest health, legal links, the
// retention settings of an environment and the pending erasures of a project.
func TestReads(t *testing.T) {
	f := &readsSuite{s: harness.StartServer(t)}
	f.configured = harness.StartServer(t, append(legalEnv(), harness.WithEnv("CTXFLOW_INGEST_STALE_HOURS", "1"))...)
	f.w = harness.SeedWorld(t, f.s)
	for i, user := range []string{"alice", "bob"} {
		harness.PostTraces(t, f.s, f.w.A.IngestKey, harness.SimpleTraceBody("reads", i+1, harness.Attribute("ctxflow.end_user.id", user))).RequireStatus(t, http.StatusOK)
	}

	t.Run("health.get (GET /api/v1/health)", func(t *testing.T) {
		t.Run("answers 200 ok without a credential, and the same for every credential", f.healthGet)
	})
	t.Run("health.ingest (GET /api/v1/health/ingest)", func(t *testing.T) {
		t.Run("answers 200 off while CTXFLOW_INGEST_STALE_HOURS is unset (README: Ingest health)", f.ingestOff)
		t.Run("answers 200 fresh with the threshold and a small age once an event was ingested", f.ingestFresh)
		t.Run("holds no tenant data: only the four fields", f.ingestFields)
	})
	t.Run("legal.get (GET /api/v1/legal)", func(t *testing.T) {
		t.Run("is null when no terms acceptance is required", f.legalNull)
		t.Run("returns the terms and privacy links and the terms version when they are configured", f.legalLinks)
	})
	t.Run("settings.get (GET .../projects/{projectId}/environments/{environmentId}/settings)", func(t *testing.T) {
		t.Run("reads the retention of the ledger: forever (null) by default, then what the owner set", f.settingsGet)
		t.Run("answers 404 for an environment of another organization under our project", f.settingsForeign)
	})
	t.Run("endUsers.erasures (GET .../projects/{projectId}/end-users/erasures)", func(t *testing.T) {
		t.Run("is empty when nothing is pending", f.erasuresEmpty)
		t.Run("lists the pending erasures with who asked and when they are erased for good, and drops a cancelled one", f.erasuresPending)
	})
}

func (f *readsSuite) healthGet(t *testing.T) {
	anon := get(t, f.s, "/api/v1/health").RequireStatus(t, http.StatusOK)
	anon.ValidateContract(t)
	body := anon.Map(t)
	harness.AssertEqual(t, [2]any{body["status"], body["db"]}, [2]any{"ok", "ok"}, "health")
	if s, _ := body["semconv"].(string); s == "" {
		t.Errorf("health without a semconv version: %s", anon.Body)
	}
	signed := harness.Get(t, f.s, f.w.A.As(harness.RoleViewer), "/api/v1/health").RequireStatus(t, http.StatusOK)
	harness.AssertEqual(t, signed.Map(t), body, "health with a credential")
}

func (f *readsSuite) ingestOff(t *testing.T) {
	r := get(t, f.s, "/api/v1/health/ingest").RequireStatus(t, http.StatusOK)
	r.ValidateContract(t)
	body := harness.Decode[ingestBody](t, r)
	harness.AssertEqual(t, [3]any{body.Status, body.Stale, body.StaleAfterHours}, [3]any{"off", false, (*float64)(nil)}, "ingest health")
}

func (f *readsSuite) ingestFresh(t *testing.T) {
	harness.PostTraces(t, f.configured, f.w.A.IngestKey, harness.SimpleTraceBody("reads", 9)).RequireStatus(t, http.StatusOK)
	r := get(t, f.configured, "/api/v1/health/ingest").RequireStatus(t, http.StatusOK)
	r.ValidateContract(t)
	body := harness.Decode[ingestBody](t, r)
	harness.AssertEqual(t, [3]any{body.Status, body.Stale, body.StaleAfterHours}, [3]any{"fresh", false, ptr(1.0)}, "ingest health")
	if body.AgeSeconds == nil || *body.AgeSeconds >= 3600 {
		t.Errorf("ageSeconds = %v, want under 3600", body.AgeSeconds)
	}
}

func (f *readsSuite) ingestFields(t *testing.T) {
	var keys []string
	for k := range get(t, f.configured, "/api/v1/health/ingest").Map(t) {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	harness.AssertEqual(t, keys, []string{"ageSeconds", "stale", "staleAfterHours", "status"}, "fields")
}

func (f *readsSuite) legalNull(t *testing.T) { assertLegalNull(t, f.s) }

func (f *readsSuite) legalLinks(t *testing.T) { assertLegalLinks(t, f.configured) }

// settingsPath is the retention settings of an environment.
func settingsPath(projectID, environmentID string) string {
	return harness.ProjectsPath + "/" + projectID + "/environments/" + environmentID + "/settings"
}

func (f *readsSuite) settingsGet(t *testing.T) {
	a, b := f.w.A.Tenant, f.w.B.Tenant
	own := settingsPath(a.ProjectID, a.EnvironmentID)
	for _, c := range harness.APICredentials(f.w.A) {
		r := harness.Get(t, f.s, c.Credential, own)
		if r.Status != http.StatusOK {
			t.Errorf("%s: status %d, want 200: %s", c.Name, r.Status, r.Body)
			continue
		}
		r.ValidateContract(t)
		harness.AssertEqual(t, r.Map(t), map[string]any{"ledgerRetentionDays": nil}, "settings of "+c.Name)
	}
	// the owner changes the retention (a mutation: response, rows, read back, other tenant)
	beforeA, beforeB := harness.SnapshotTenant(t, a.TenantID), harness.SnapshotTenant(t, b.TenantID)
	set := harness.API(t, f.s, f.w.A.As(harness.RoleOwner), http.MethodPatch, own, map[string]any{"ledgerRetentionDays": 30}).RequireStatus(t, http.StatusOK)
	set.ValidateContract(t)
	harness.AssertEqual(t, set.Map(t), map[string]any{"ledgerRetentionDays": float64(30)}, "settings")
	harness.AssertEqual(t, harness.One[int](t, `select ledger_retention_days from environment where id = $1`, a.EnvironmentID), 30, "ledger_retention_days")
	read := harness.Get(t, f.s, f.w.A.As(harness.RoleViewer), own).RequireStatus(t, http.StatusOK)
	read.ValidateContract(t)
	harness.AssertEqual(t, read.Map(t), map[string]any{"ledgerRetentionDays": float64(30)}, "settings read back")
	harness.AssertEqual(t, harness.ChangedTables(beforeA, harness.SnapshotTenant(t, a.TenantID)), []string{"environment"}, "changed tables")
	harness.AssertUnchanged(t, b.TenantID, beforeB)
}

func (f *readsSuite) settingsForeign(t *testing.T) {
	r := harness.Get(t, f.s, f.w.A.As(harness.RoleOwner), settingsPath(f.w.A.Tenant.ProjectID, f.w.B.Tenant.EnvironmentID))
	harness.AssertErrorCode(t, r, http.StatusNotFound, "NOT_FOUND")
}

// erasures reads the pending erasures of the project of A as cred.
func (f *readsSuite) erasures(t *testing.T, cred harness.Credential) []pendingErasure {
	t.Helper()
	r := harness.Get(t, f.s, cred, harness.ProjectsPath+"/"+f.w.A.Tenant.ProjectID+"/end-users/erasures").RequireStatus(t, http.StatusOK)
	r.ValidateContract(t)
	return harness.Decode[struct {
		Erasures []pendingErasure `json:"erasures"`
	}](t, r).Erasures
}

func (f *readsSuite) erasuresEmpty(t *testing.T) {
	harness.AssertEqual(t, len(f.erasures(t, f.w.A.As(harness.RoleOwner))), 0, "pending erasures")
}

func (f *readsSuite) erasuresPending(t *testing.T) {
	owner := f.w.A.As(harness.RoleOwner)
	base := harness.ProjectsPath + "/" + f.w.A.Tenant.ProjectID + "/end-users"
	for _, user := range []string{"alice", "bob"} {
		harness.API(t, f.s, owner, http.MethodPost, base+"/erase", map[string]any{"userId": user}).RequireStatus(t, http.StatusOK)
	}
	before := harness.SnapshotTenant(t, f.w.A.Tenant.TenantID)
	list := f.erasures(t, f.w.A.As(harness.RoleAdmin))
	var users []string
	var asked []int64
	for _, e := range list {
		users = append(users, e.UserID)
		requested := harness.ParseISO(t, e.RequestedAt)
		asked = append(asked, requested.UnixMilli())
		if e.RequestedBy == nil || *e.RequestedBy != "it" {
			t.Errorf("requestedBy of %s = %v, want it", e.UserID, e.RequestedBy)
		}
		if !harness.ParseISO(t, e.EraseAt).After(requested) {
			t.Errorf("eraseAt %s of %s is not after requestedAt %s", e.EraseAt, e.UserID, e.RequestedAt)
		}
	}
	slices.Sort(users)
	harness.AssertEqual(t, users, []string{"alice", "bob"}, "users")
	// contract: oldest first
	harness.AssertEqual(t, slices.IsSorted(asked), true, "oldest first")
	harness.AssertUnchanged(t, f.w.A.Tenant.TenantID, before)

	harness.API(t, f.s, owner, http.MethodPost, base+"/erase/cancel", map[string]any{"userId": "alice"}).RequireStatus(t, http.StatusOK)
	var after []string
	for _, e := range f.erasures(t, owner) {
		after = append(after, e.UserID)
	}
	harness.AssertEqual(t, after, []string{"bob"}, "pending after a cancel")
}
