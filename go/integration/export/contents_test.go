//go:build integration

package export

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// TestProjectExportContents checks what the export holds: the manifest, the chained ledger rows and the text rows.
func TestProjectExportContents(t *testing.T) {
	f := &suite{s: harness.StartServer(t)}
	t.Run("writes the manifest, the chained ledger rows and the text rows with their stored values, and changes nothing", f.stored)
	t.Run("exports expired text as a row with a null value and its expired_at, once the text sweep ran", f.expired)
	t.Run("does not export a deleted environment", f.deletedEnvironment)
}

func (f *suite) stored(t *testing.T) {
	w := harness.SeedWorld(t, f.s)
	a1 := w.A.Tenant
	a2 := harness.SeedEnvironment(t, a1, "staging")
	const text = "café ✓ text"
	f.ingest(t, a1, "d1", 2, text)
	f.ingest(t, a2, "d2", 1, "")
	before := harness.SnapshotTenant(t, a1.TenantID)
	ledgerBefore := harness.One[int](t, `select count(*)::int from evidence_event where project_id = $1`, a1.ProjectID)

	lines := f.lines(t, w.A.As(harness.RoleOwner), a1.ProjectID)
	manifest := harness.First(t, lines, "export lines")
	harness.Equal(t, "first line", manifest.Type, "manifest")
	harness.Equal(t, "manifest project", manifest.Project.ID, a1.ProjectID)
	// Environments are in creation order.
	harness.Equal(t, "manifest environments", harness.Pluck(manifest.Environments, func(e harness.ExportEnvEntry) string { return e.ID }),
		[]string{a1.EnvironmentID, a2.EnvironmentID})
	if exported := harness.ParseTime(t, manifest.ExportedAt); exported.After(time.Now()) {
		t.Errorf("exported_at %s is in the future", manifest.ExportedAt)
	}

	// Ledger rows: every kind, in seq order, each linked to the previous by hash.
	for _, env := range []harness.Tenant{a1, a2} {
		assertChained(t, lines, env)
	}
	// Text rows: the value as stored, its size in bytes, not truncated, not expired.
	texts := harness.Select(lines, func(l harness.ExportLine) bool { return l.Type == "text" && l.EnvironmentID == a1.EnvironmentID })
	harness.Equal(t, "text rows", len(texts), 2)
	for _, row := range texts {
		harness.Equal(t, "text row", [6]any{row.Value != nil && *row.Value == text, row.Key, row.Location, row.Position, row.Bytes, row.Truncated},
			[6]any{true, "input.value", "span", 0, len(text), false})
		if row.ExpiredAt != nil {
			t.Errorf("expired_at %s, want null", *row.ExpiredAt)
		}
	}
	// Nothing changed: the export is a read (no limit configured, so no counter either).
	harness.AssertUnchanged(t, a1.TenantID, before)
	harness.Equal(t, "ledger rows", harness.One[int](t, `select count(*)::int from evidence_event where project_id = $1`, a1.ProjectID), ledgerBefore)
	harness.Equal(t, "limit counters", harness.One[int](t, `select count(*)::int from limit_counter where tenant_id = $1`, a1.TenantID), 0)
}

func (f *suite) expired(t *testing.T) {
	tenant := harness.SeedTenant(t, "export-expired")
	cred := harness.Credential{Cookie: harness.SeedSession(t, tenant)}
	f.ingest(t, tenant, "e1", 1, "will expire")
	harness.API(t, f.s, cred, http.MethodPatch, harness.ProjectsPath+"/"+tenant.ProjectID+"/settings",
		map[string]any{"textRetentionDays": 1}).RequireStatus(t, http.StatusOK)
	// SQL on purpose: received_at is the server clock, and the API cannot make text older.
	harness.Exec(t, `update span_text set received_at = now() - interval '3 days' where project_id = $1`, tenant.ProjectID)
	harness.RunTaskUntil(t, f.s, harness.TaskTextSweep, func() bool {
		return harness.One[int](t, `select count(*)::int from span_text where project_id = $1 and value is not null`, tenant.ProjectID) == 0
	}, 0)

	row := harness.Only(t, harness.Select(f.lines(t, cred, tenant.ProjectID), func(l harness.ExportLine) bool { return l.Type == "text" }), "text rows")
	if row.Value != nil {
		t.Errorf("value %q, want null", *row.Value)
	}
	harness.Deref(t, row.ExpiredAt, "expired_at")
	harness.Equal(t, "key", row.Key, "input.value")
	harness.Equal(t, "rows with content hashes", harness.One[int](t,
		`select count(*)::int from span_text where project_id = $1 and content_hashes is not null`, tenant.ProjectID), 0)
}

func (f *suite) deletedEnvironment(t *testing.T) {
	w := harness.SeedWorld(t, f.s)
	kept := w.A.Tenant
	gone := harness.SeedEnvironment(t, kept, "to-delete")
	f.ingest(t, kept, "a7", 1, "")
	f.ingest(t, gone, "a8", 1, "")
	owner := w.A.As(harness.RoleOwner)
	harness.API(t, f.s, owner, http.MethodDelete, harness.ProjectsPath+"/"+kept.ProjectID+"/environments/"+gone.EnvironmentID, nil).
		RequireStatus(t, http.StatusOK)

	res := f.get(t, owner, kept.ProjectID, "").RequireStatus(t, http.StatusOK)
	lines := harness.ParseExportLines(t, string(res.Body))
	manifest := harness.First(t, lines, "export lines")
	harness.Equal(t, "manifest environments", harness.Pluck(manifest.Environments, func(e harness.ExportEnvEntry) string { return e.ID }),
		[]string{kept.EnvironmentID})
	if strings.Contains(string(res.Body), gone.EnvironmentID) {
		t.Errorf("the export holds the deleted environment %s", gone.EnvironmentID)
	}
	harness.Find(t, lines, "an event of the kept environment", func(l harness.ExportLine) bool {
		return l.Type == "event" && l.EnvironmentID == kept.EnvironmentID
	})
}

// assertChained checks the ledger rows of an environment in the export: every kind, each linked to the previous by hash,
// the last one the head of the chain.
func assertChained(t *testing.T, lines []harness.ExportLine, env harness.Tenant) {
	t.Helper()
	rows := harness.Select(lines, func(l harness.ExportLine) bool { return l.Type == "event" && l.EnvironmentID == env.EnvironmentID })
	kinds := map[string]bool{}
	for i, row := range rows {
		kinds[row.Kind] = true
		if row.Hash == "" || row.ContentHash == "" || row.RedactedAt != nil {
			t.Errorf("row %d of %s: hash %q, content hash %q, redacted at %v", i, env.EnvironmentID, row.Hash, row.ContentHash, row.RedactedAt)
		}
		var want *string
		if i > 0 {
			want = &rows[i-1].Hash
		}
		harness.Equal(t, "prev_hash", row.PrevHash, want)
	}
	harness.Equal(t, "kinds", kinds, map[string]bool{"span": true, "resource": true, "scope": true})
	harness.First(t, rows, "ledger rows of "+env.EnvironmentID)
	harness.Equal(t, "last hash", rows[len(rows)-1].Hash, harness.HeadOf(t, env).Hash)
}
