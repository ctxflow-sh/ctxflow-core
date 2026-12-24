//go:build integration

package projects

import (
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// lifecycle is the state of the one long case of the project routes: the steps follow the life of one project.
type lifecycle struct {
	*suite
	owner   harness.Credential
	admin   harness.Credential
	tenantA harness.Tenant
	bBefore harness.TenantSnapshot
	// seedRow is the project of the world, which no step may change.
	seedRow harness.ProjectRow

	project harness.Project
	row     harness.ProjectRow
	// dev, staging and prod are the environments the project is created with.
	dev, staging, prod harness.EnvRow
	// the keys: dev, a dev key revoked by hand, prod and staging.
	devKey, handKey, prodKey, stagingKey harness.MintedSecret
	handRevokedAt, stagingDeletedAt      time.Time
	// deletedAt is the time the project was marked deleted.
	deletedAt time.Time
}

func (f *suite) lifecycle(t *testing.T) {
	l := &lifecycle{
		suite: f, owner: f.owner(), admin: f.w.A.As(harness.RoleAdmin), tenantA: f.w.A.Tenant,
		bBefore: harness.SnapshotTenant(t, f.w.B.Tenant.TenantID), seedRow: harness.ProjectRowOf(t, f.w.A.Tenant.ProjectID),
	}
	l.create(t)
	l.nameConflict(t)
	l.renaming(t)
	l.settings(t)
	l.keysAndData(t)
	l.deleteImpactAndEarlyDelete(t)
	l.deleteProject(t)
	l.readBackDeleted(t)
	l.restore(t)
	l.deleteAgainAndPurge(t)
	l.sweep(t)
}

// p is the route of the project under test.
func (l *lifecycle) p(suffix string) string { return path(l.project.ID, suffix) }

func (l *lifecycle) do(t *testing.T, cred harness.Credential, method, route string, body any) harness.Resp {
	t.Helper()
	return harness.API(t, l.s, cred, method, route, body)
}

// assertIngest posts one span with the key and checks the HTTP status.
func (l *lifecycle) assertIngest(t *testing.T, secret string, want int, what string) {
	t.Helper()
	got := harness.PostTraces(t, l.s, secret, harness.SimpleTraceBody("projects-it", 1)).Status
	harness.Equal(t, "ingest status with "+what, got, want)
}

// assertOthersUnchanged checks the project of the world and the other tenant.
func (l *lifecycle) assertOthersUnchanged(t *testing.T) {
	t.Helper()
	harness.Equal(t, "the other project of the organization", harness.ProjectRowOf(t, l.tenantA.ProjectID), l.seedRow)
	harness.AssertUnchanged(t, l.w.B.Tenant.TenantID, l.bBefore)
}

// projectAudit lists the audit rows of the event that are about the project itself (not one of its environments).
func (l *lifecycle) projectAudit(t *testing.T, event string) []harness.AuditRow {
	t.Helper()
	var out []harness.AuditRow
	for _, r := range harness.PurgeAudit(t, l.project.ID, "", event) {
		if r.Scope == "project" {
			out = append(out, r)
		}
	}
	return out
}

func (l *lifecycle) envList(t *testing.T) []string {
	t.Helper()
	var ids []string
	for _, e := range harness.OK[[]harness.Environment](t, l.do(t, l.owner, http.MethodGet, l.p("/environments"), nil)) {
		ids = append(ids, e.ID)
	}
	return ids
}

func (l *lifecycle) pending(t *testing.T) []harness.PendingDeletion {
	t.Helper()
	return harness.ListPending(t, l.s, l.owner, l.project.ID)
}

func (l *lifecycle) impact(t *testing.T, suffix string) harness.DeleteImpact {
	t.Helper()
	return harness.GetImpact(t, l.s, l.owner, l.p(suffix))
}

// assertProject checks the identity fields of a project body against what the test knows.
func (l *lifecycle) assertProject(t *testing.T, p harness.Project, name, slug string) {
	t.Helper()
	harness.Equal(t, "tenantId", p.TenantID, l.tenantA.TenantID)
	harness.Equal(t, "name", p.Name, name)
	harness.Equal(t, "slug", p.Slug, slug)
	harness.Equal(t, "kind", p.Kind, "standard")
}

func (l *lifecycle) create(t *testing.T) {
	auditBefore := harness.PurgeAuditCount(t, l.tenantA.TenantID)
	l.project = harness.OK[harness.Project](t, l.do(t, l.owner, http.MethodPost, harness.ProjectsPath, map[string]any{"name": "  Alpha Project  "}))
	l.assertProject(t, l.project, "Alpha Project", "alpha-project")
	harness.Equal(t, "storeText", l.project.StoreText, true)
	harness.Equal(t, "deletedAt", l.project.DeletedAt, nil)
	// No plan limit: the default text retention is 30 days.
	harness.Equal(t, "textRetentionDays", l.project.TextRetentionDays, 30)

	row := harness.ProjectRowOf(t, l.project.ID)
	l.row = row
	harness.Equal(t, "row tenant", row.TenantID, l.tenantA.TenantID)
	harness.Equal(t, "row identity", [3]string{row.Name, row.Slug, row.Kind}, [3]string{"Alpha Project", "alpha-project", "standard"})
	harness.Equal(t, "row store_text", row.StoreText, true)
	harness.Equal(t, "row deleted_at", row.DeletedAt, nil)
	harness.AssertISO(t, "createdAt", l.project.CreatedAt, row.CreatedAt)
	harness.Equal(t, "row text_retention_days", row.TextRetentionDays, 30)

	l.assertDefaultEnvironments(t)
	harness.Equal(t, "api keys of a new project", len(harness.KeyRowsOf(t, l.project.ID, "")), 0)
	harness.Equal(t, "purge_audit rows", harness.PurgeAuditCount(t, l.tenantA.TenantID), auditBefore)
	l.assertOthersUnchanged(t)

	listed := l.listProjects(t, l.owner)
	harness.Equal(t, "first project of the list", harness.First(t, listed, "the project list"), l.project)
	harness.Find(t, listed, "the project of the world", func(p harness.Project) bool { return p.ID == l.tenantA.ProjectID })
	harness.Equal(t, "project read back", l.getProject(t, l.owner, l.project.ID), l.project)
}

// assertDefaultEnvironments checks the three environments a project is created with, in the database and in the list.
func (l *lifecycle) assertDefaultEnvironments(t *testing.T) {
	t.Helper()
	envs := harness.EnvRowsOf(t, l.project.ID)
	var names [][2]string
	created := map[time.Time]bool{}
	for _, e := range envs {
		names = append(names, [2]string{e.Name, e.Slug})
		created[e.CreatedAt] = true
		harness.Equal(t, "environment tenant", e.TenantID, l.tenantA.TenantID)
		harness.Equal(t, "environment deleted_at", e.DeletedAt, nil)
		harness.Equal(t, "environment ledger_retention_days", e.LedgerRetentionDays, nil)
		harness.Equal(t, "environment ignored_attributes", e.IgnoredAttributes, map[string]any{})
	}
	harness.Equal(t, "environments", names, [][2]string{{"Development", "dev"}, {"Staging", "staging"}, {"Production", "prod"}})
	harness.Equal(t, "distinct creation times", len(created), 3)
	l.dev, l.staging, l.prod = envs[0], envs[1], envs[2]

	var slugs []string
	for _, e := range harness.OK[[]harness.Environment](t, l.do(t, l.owner, http.MethodGet, l.p("/environments"), nil)) {
		slugs = append(slugs, e.Slug)
	}
	harness.Equal(t, "environment slugs", slugs, []string{"dev", "staging", "prod"})
	harness.Equal(t, "environment ids", l.envList(t), []string{l.dev.ID, l.staging.ID, l.prod.ID})
	for _, e := range envs {
		s := l.do(t, l.owner, http.MethodGet, l.p("/environments/"+e.ID+"/settings"), nil).RequireStatus(t, http.StatusOK)
		s.ValidateContract(t)
		harness.Equal(t, "environment settings", s.Map(t), map[string]any{"ledgerRetentionDays": nil})
	}
}

func (l *lifecycle) nameConflict(t *testing.T) {
	before := countProjects(t, l.tenantA.TenantID)
	harness.AssertCode(t, l.do(t, l.owner, http.MethodPost, harness.ProjectsPath, map[string]any{"name": "Alpha Project"}), http.StatusConflict, "CONFLICT")
	harness.Equal(t, "projects after a name conflict", countProjects(t, l.tenantA.TenantID), before)
}

// rename PATCHes the name and returns the project, checked against the contract.
func (l *lifecycle) rename(t *testing.T, name string) harness.Project {
	t.Helper()
	return harness.OK[harness.Project](t, l.do(t, l.owner, http.MethodPatch, l.p(""), map[string]any{"name": name}))
}

// renaming checks that the slug is stable and that a rename needs no unique name.
func (l *lifecycle) renaming(t *testing.T) {
	want := l.project
	want.Name = "Alpha Renamed"
	harness.Equal(t, "renamed project", l.rename(t, "  Alpha Renamed "), want)
	wantRow := l.row
	wantRow.Name = "Alpha Renamed"
	harness.Equal(t, "renamed row", harness.ProjectRowOf(t, l.project.ID), wantRow)
	for _, e := range harness.EnvRowsOf(t, l.project.ID) {
		harness.Equal(t, "environment deleted_at after a rename", e.DeletedAt, nil)
	}
	// another project may already hold the name: the rename succeeds
	dup := l.rename(t, "world-a")
	harness.Equal(t, "rename to a taken name", [2]string{dup.Name, dup.Slug}, [2]string{"world-a", "alpha-project"})
	harness.Equal(t, "slug after renaming back", l.rename(t, "Alpha Renamed").Slug, "alpha-project")
	got := l.getProject(t, l.owner, l.project.ID)
	harness.Equal(t, "project read back", [2]string{got.Name, got.Slug}, [2]string{"Alpha Renamed", "alpha-project"})
	l.row = wantRow
}

// settings checks that only the given fields change.
func (l *lifecycle) settings(t *testing.T) {
	patch := func(body map[string]any) map[string]any {
		r := l.do(t, l.owner, http.MethodPatch, l.p("/settings"), body).RequireStatus(t, http.StatusOK)
		r.ValidateContract(t)
		return r.Map(t)
	}
	harness.Equal(t, "settings", patch(map[string]any{"storeText": false, "textRetentionDays": 10}),
		map[string]any{"storeText": false, "textRetentionDays": float64(10)})
	row := harness.ProjectRowOf(t, l.project.ID)
	harness.Equal(t, "settings row", [4]any{row.StoreText, row.TextRetentionDays, row.Name, row.Slug},
		[4]any{false, 10, "Alpha Renamed", "alpha-project"})
	harness.Equal(t, "settings after a partial patch", patch(map[string]any{"storeText": true}),
		map[string]any{"storeText": true, "textRetentionDays": float64(10)})
	got := l.getProject(t, l.owner, l.project.ID)
	harness.Equal(t, "project read back", [2]any{got.StoreText, got.TextRetentionDays}, [2]any{true, 10})
	harness.Equal(t, "environments", len(harness.EnvRowsOf(t, l.project.ID)), 3)
}

// keysAndData mints the keys (dev has an active one and one revoked by hand, prod and staging one each) and ingests.
func (l *lifecycle) keysAndData(t *testing.T) {
	mint := func(env harness.EnvRow, name string) harness.MintedSecret {
		return harness.MintAPIKey(t, l.s, l.owner, l.project.ID, env.ID, name)
	}
	l.devKey, l.handKey = mint(l.dev, "dev-key"), mint(l.dev, "dev-hand")
	l.prodKey, l.stagingKey = mint(l.prod, "prod-key"), mint(l.staging, "staging-key")
	l.do(t, l.owner, http.MethodPost, l.p("/environments/"+l.dev.ID+"/api-keys/"+l.handKey.ID+"/revoke"), map[string]any{}).RequireStatus(t, http.StatusOK)
	l.assertIngest(t, l.prodKey.Secret, http.StatusOK, "the prod key")
	l.handRevokedAt = harness.Deref(t, l.keyRevokedAt(t, l.handKey.ID), "revoked_at of the key revoked by hand")
}

// keyRevokedAt is the revoked_at of a key of the project, nil when it is active.
func (l *lifecycle) keyRevokedAt(t *testing.T, id string) *time.Time {
	t.Helper()
	return harness.KeyRevokedAt(t, l.project.ID, "", id)
}

// assertRevokedAt checks the revoked_at of the key: nil when want is nil, else the same instant.
func (l *lifecycle) assertRevokedAt(t *testing.T, id string, want *time.Time, what string) {
	t.Helper()
	harness.AssertSameNullableTime(t, what, l.keyRevokedAt(t, id), want)
}

// assertDeletedAt checks the deleted_at of the environment: nil when want is nil, else the same instant.
func (l *lifecycle) assertDeletedAt(t *testing.T, id string, want *time.Time, what string) {
	t.Helper()
	harness.AssertSameNullableTime(t, what, harness.EnvRowOf(t, id).DeletedAt, want)
}

// deleteImpactAndEarlyDelete reads the impact of deleting the live project, then deletes `staging` on its own.
func (l *lifecycle) deleteImpactAndEarlyDelete(t *testing.T) {
	impact := l.impact(t, "/delete-impact")
	harness.Equal(t, "impact projects", impact.Projects, nil)
	harness.Equal(t, "impact environments", impact.Environments, new(3))
	harness.Equal(t, "impact active keys", impact.ActiveAPIKeys, 3)
	if impact.Spans <= 0 || impact.LastIngestAt == nil {
		t.Errorf("impact = %+v, want spans and a last ingest", impact)
	}
	l.do(t, l.owner, http.MethodDelete, l.p("/environments/"+l.staging.ID), nil).RequireStatus(t, http.StatusOK)
	l.stagingDeletedAt = harness.Deref(t, harness.EnvRowOf(t, l.staging.ID).DeletedAt, "deleted_at of staging")
}

func (l *lifecycle) deleteProject(t *testing.T) {
	result := harness.OK[harness.DeleteResult](t, l.do(t, l.owner, http.MethodDelete, l.p(""), nil))
	harness.Equal(t, "graceDays", result.GraceDays, harness.GraceDays)
	l.deletedAt = harness.Deref(t, harness.ProjectRowOf(t, l.project.ID).DeletedAt, "deleted_at of the project")
	harness.Equal(t, "purgeAfter", harness.ParseTime(t, result.PurgeAfter).UnixMilli(), l.deletedAt.UnixMilli()+harness.GraceMillis)
	// environments: the live ones take the time of the project, the one deleted earlier keeps its own
	l.assertDeletedAt(t, l.dev.ID, &l.deletedAt, "dev")
	l.assertDeletedAt(t, l.prod.ID, &l.deletedAt, "prod")
	l.assertDeletedAt(t, l.staging.ID, &l.stagingDeletedAt, "staging")
	// keys: revoked with the project, except the one revoked by hand and the one of staging
	l.assertRevokedAt(t, l.devKey.ID, &l.deletedAt, "dev key")
	l.assertRevokedAt(t, l.prodKey.ID, &l.deletedAt, "prod key")
	l.assertRevokedAt(t, l.handKey.ID, &l.handRevokedAt, "hand-revoked key")
	l.assertRevokedAt(t, l.stagingKey.ID, &l.stagingDeletedAt, "staging key")
	// audit: one `requested` row of the project, by the owner
	requested := l.projectAudit(t, "requested")
	harness.Equal(t, "requested audit rows of the project", len(requested), 1)
	row := harness.First(t, requested, "requested audit rows")
	harness.Equal(t, "audit environment", row.EnvironmentID, nil)
	harness.Equal(t, "audit requested_by", row.RequestedBy, new(l.w.A.UserIDs[harness.RoleOwner]))
	harness.AssertSameNullableTime(t, "audit requested_at", row.RequestedAt, &l.deletedAt)
	l.assertOthersUnchanged(t)
	l.assertIngest(t, l.tenantA.Secret, http.StatusOK, "the key of the other project")
}

// readBackDeleted checks what the API says about a project that waits for its purge.
func (l *lifecycle) readBackDeleted(t *testing.T) {
	for _, route := range []string{"", "/environments", "/delete-impact"} {
		harness.AssertCode(t, l.do(t, l.owner, http.MethodGet, l.p(route), nil), http.StatusNotFound, "NOT_FOUND")
	}
	for _, p := range l.listProjects(t, l.owner) {
		if p.ID == l.project.ID {
			t.Error("the list holds the deleted project")
		}
	}
	l.assertIngest(t, l.devKey.Secret, http.StatusUnauthorized, "the revoked dev key")
	l.assertIngest(t, l.prodKey.Secret, http.StatusUnauthorized, "the revoked prod key")

	pending := l.pending(t)
	ids := map[string]bool{}
	for _, e := range pending {
		ids[e.ID] = true
		harness.Equal(t, "purgeAfter of "+e.ID, harness.ParseTime(t, e.PurgeAfter).UnixMilli(), harness.ParseTime(t, e.DeletedAt).UnixMilli()+harness.GraceMillis)
	}
	harness.Equal(t, "pending environments", ids, map[string]bool{l.dev.ID: true, l.staging.ID: true, l.prod.ID: true})
	harness.First(t, pending, "pending environments")
	last := pending[len(pending)-1]
	harness.Equal(t, "last pending environment", [2]any{last.ID, last.Purging}, [2]any{l.staging.ID, false})
	harness.AssertISO(t, "deletedAt of the last pending environment", last.DeletedAt, l.stagingDeletedAt)

	// every deleted environment counts; the keys are those revoked at the time of the project
	impact := l.impact(t, "/pending-impact")
	harness.Equal(t, "pending impact projects", impact.Projects, nil)
	harness.Equal(t, "pending impact environments", impact.Environments, new(3))
	harness.Equal(t, "pending impact active keys", impact.ActiveAPIKeys, 2)
	// a second delete is a 404 and writes no audit row
	harness.AssertCode(t, l.do(t, l.owner, http.MethodDelete, l.p(""), nil), http.StatusNotFound, "NOT_FOUND")
	harness.Equal(t, "requested audit rows after a second delete", len(l.projectAudit(t, "requested")), 1)
}

// restore brings back what this delete took, nothing else.
func (l *lifecycle) restore(t *testing.T) {
	r := l.do(t, l.admin, http.MethodPost, l.p("/restore"), map[string]any{}).RequireStatus(t, http.StatusOK)
	r.ValidateContract(t)
	harness.Equal(t, "restore result", r.Map(t), map[string]any{"restored": true})
	harness.Equal(t, "project deleted_at", harness.ProjectRowOf(t, l.project.ID).DeletedAt, nil)
	l.assertDeletedAt(t, l.dev.ID, nil, "dev")
	l.assertDeletedAt(t, l.prod.ID, nil, "prod")
	l.assertDeletedAt(t, l.staging.ID, &l.stagingDeletedAt, "staging")
	l.assertRevokedAt(t, l.devKey.ID, nil, "dev key")
	l.assertRevokedAt(t, l.prodKey.ID, nil, "prod key")
	l.assertRevokedAt(t, l.handKey.ID, &l.handRevokedAt, "hand-revoked key")
	l.assertRevokedAt(t, l.stagingKey.ID, &l.stagingDeletedAt, "staging key")
	cancelled := harness.PurgeAudit(t, l.project.ID, "", "cancelled")
	harness.Equal(t, "cancelled audit rows", len(cancelled), 1)
	l.assertProjectAuditRow(t, harness.First(t, cancelled, "cancelled audit rows"), l.w.A.UserIDs[harness.RoleAdmin])
	harness.Equal(t, "requested audit rows after the restore", len(l.projectAudit(t, "requested")), 1)

	// read back
	got := l.getProject(t, l.owner, l.project.ID)
	harness.Equal(t, "project read back", [2]any{got.ID, got.DeletedAt}, [2]any{l.project.ID, (*string)(nil)})
	harness.Find(t, l.listProjects(t, l.owner), "the restored project", func(p harness.Project) bool { return p.ID == l.project.ID })
	harness.Equal(t, "environments after the restore", l.envList(t), []string{l.dev.ID, l.prod.ID})
	var pendingIDs []string
	for _, e := range l.pending(t) {
		pendingIDs = append(pendingIDs, e.ID)
	}
	harness.Equal(t, "pending environments after the restore", pendingIDs, []string{l.staging.ID})
	l.assertIngest(t, l.prodKey.Secret, http.StatusOK, "the restored prod key")
	l.assertIngest(t, l.devKey.Secret, http.StatusOK, "the restored dev key")
	l.assertIngest(t, l.handKey.Secret, http.StatusUnauthorized, "the key revoked by hand")
	l.assertIngest(t, l.stagingKey.Secret, http.StatusUnauthorized, "the staging key")
	// restoring again: no longer pending, nothing is written
	harness.AssertCode(t, l.do(t, l.owner, http.MethodPost, l.p("/restore"), map[string]any{}), http.StatusNotFound, "NOT_FOUND")
	harness.Equal(t, "cancelled audit rows after a second restore", len(harness.PurgeAudit(t, l.project.ID, "", "cancelled")), 1)
}

// assertProjectAuditRow checks that an audit row is about the project itself, asked by the user.
func (l *lifecycle) assertProjectAuditRow(t *testing.T, r harness.AuditRow, requestedBy string) {
	t.Helper()
	harness.Equal(t, "audit row", [3]any{r.Scope, r.EnvironmentID, r.RequestedBy}, [3]any{"project", (*string)(nil), new(requestedBy)})
}

// deleteAgainAndPurge deletes the project again and asks to purge it now.
func (l *lifecycle) deleteAgainAndPurge(t *testing.T) {
	l.do(t, l.owner, http.MethodDelete, l.p(""), nil).RequireStatus(t, http.StatusOK)
	r := l.do(t, l.admin, http.MethodPost, l.p("/purge"), map[string]any{}).RequireStatus(t, http.StatusOK)
	r.ValidateContract(t)
	harness.Equal(t, "purge result", r.Map(t), map[string]any{"purging": true})
	expedited := l.projectAudit(t, "expedited")
	harness.Equal(t, "expedited audit rows", len(expedited), 1)
	l.assertProjectAuditRow(t, harness.First(t, expedited, "expedited audit rows"), l.w.A.UserIDs[harness.RoleAdmin])

	// The purge runs in the background and may finish before these reads. While the project exists the restore is
	// refused (409) and its environments say `purging`; once the sweep removed it the restore is a 404 or a 409.
	// The sweep itself is asserted afterwards in any case.
	lateRestore := l.do(t, l.owner, http.MethodPost, l.p("/restore"), map[string]any{})
	latePending := l.pending(t)
	latePendingImpact := l.do(t, l.owner, http.MethodGet, l.p("/pending-impact"), nil)
	if _, exists := harness.FindProjectRow(t, l.project.ID); exists {
		harness.AssertCode(t, lateRestore, http.StatusConflict, "CONFLICT")
		for _, e := range latePending {
			if !e.Purging {
				t.Errorf("environment %s is not purging", e.ID)
			}
		}
		harness.Equal(t, "pending-impact while purging", latePendingImpact.Status, http.StatusOK)
	} else if lateRestore.Status != http.StatusNotFound && lateRestore.Status != http.StatusConflict {
		t.Errorf("late restore -> %d, want 404 or 409", lateRestore.Status)
	}
	harness.AssertCode(t, l.do(t, l.owner, http.MethodGet, l.p(""), nil), http.StatusNotFound, "NOT_FOUND")
}

// sweep runs the purge job and checks what it removed and what it left.
func (l *lifecycle) sweep(t *testing.T) {
	harness.RunTaskUntil(t, l.s, harness.TaskPurgeSweep, func() bool {
		_, exists := harness.FindProjectRow(t, l.project.ID)
		return !exists
	}, 0)
	harness.Equal(t, "environments after the purge", len(harness.EnvRowsOf(t, l.project.ID)), 0)
	harness.Equal(t, "keys after the purge", len(harness.KeyRowsOf(t, l.project.ID, "")), 0)
	purged := harness.PurgeAudit(t, l.project.ID, "", "purged")
	if len(purged) == 0 {
		t.Fatal("no purged audit row")
	}
	harness.Equal(t, "a complete project row", slices.ContainsFunc(purged, func(r harness.AuditRow) bool { return r.Scope == "project" && r.Complete }), true)
	l.assertEnvironmentsPurged(t, purged)
	events := 0
	for _, r := range purged {
		events += r.RowCounts["evidence_event"]
	}
	if events == 0 {
		t.Error("the purge removed no evidence_event rows")
	}
	// the audit of the earlier steps stays: staging on its own, the project, and the project after the restore
	harness.Equal(t, "requested audit rows", len(harness.PurgeAudit(t, l.project.ID, "", "requested")), 3)
	harness.Equal(t, "cancelled audit rows", len(harness.PurgeAudit(t, l.project.ID, "", "cancelled")), 1)
	harness.Equal(t, "expedited audit rows", len(harness.PurgeAudit(t, l.project.ID, "", "expedited")), 1)
	for _, c := range []struct{ method, suffix string }{{http.MethodGet, ""}, {http.MethodGet, "/pending-impact"}, {http.MethodPost, "/purge"}, {http.MethodPost, "/restore"}} {
		var body any
		if c.method == http.MethodPost {
			body = map[string]any{}
		}
		harness.AssertCode(t, l.do(t, l.owner, c.method, l.p(c.suffix), body), http.StatusNotFound, "NOT_FOUND")
	}
	l.assertOthersUnchanged(t)
	l.assertIngest(t, l.tenantA.Secret, http.StatusOK, "the key of the other project")
}

// assertEnvironmentsPurged checks that the purge of every environment finished, on the request of the owner.
func (l *lifecycle) assertEnvironmentsPurged(t *testing.T, purged []harness.AuditRow) {
	t.Helper()
	owner := new(l.w.A.UserIDs[harness.RoleOwner])
	for _, e := range []harness.EnvRow{l.dev, l.staging, l.prod} {
		var rows []harness.AuditRow
		for _, r := range purged {
			if r.EnvironmentID != nil && *r.EnvironmentID == e.ID {
				rows = append(rows, r)
				harness.Equal(t, "purged requested_by of "+e.Slug, r.RequestedBy, owner)
			}
		}
		if len(rows) == 0 || !rows[len(rows)-1].Complete {
			t.Errorf("the purge of %s is not complete: %+v", e.Slug, rows)
		}
	}
}

// scoredConversation is a project made through the API with one conversation whose score was written and corrected.
type scoredConversation struct {
	tenant harness.Tenant
	ref    string
}

func (f *suite) scoresRoute(c scoredConversation) string {
	return path(c.tenant.ProjectID, "/environments/"+c.tenant.EnvironmentID+"/scores")
}

func (f *suite) newScoredConversation(t *testing.T, name string) scoredConversation {
	t.Helper()
	p := harness.OK[harness.Project](t, harness.API(t, f.s, f.owner(), http.MethodPost, harness.ProjectsPath, map[string]any{"name": name}))
	env := harness.First(t, harness.EnvRowsOf(t, p.ID), "environments of "+name)
	key := harness.MintAPIKey(t, f.s, f.owner(), p.ID, env.ID, "scores")
	c := scoredConversation{tenant: harness.Tenant{TenantID: f.w.A.Tenant.TenantID, ProjectID: p.ID, EnvironmentID: env.ID, Secret: key.Secret}}
	harness.IngestOK(t, f.s, key.Secret, harness.ConversationTurn(1, "kept-or-deleted", "dana"))
	c.ref = harness.ConversationRefOf(t, f.s, f.owner(), c.tenant, "kept-or-deleted", 1)
	for _, like := range []bool{true, false} {
		harness.API(t, f.s, f.owner(), http.MethodPost, f.scoresRoute(c), map[string]any{
			"conversationRef": c.ref, "scores": []any{map[string]any{"field": "resolved", "like": like, "comment": "checked"}},
		}).RequireStatus(t, http.StatusOK)
	}
	rows := harness.ScoreRows(t, c.tenant)
	harness.Equal(t, "score rows of "+name+", the current and the replaced one", len(rows), 2)
	for _, r := range rows {
		harness.Equal(t, "score row target of "+name, [2]string{r.TraceID, r.ConversationRef}, [2]string{"", c.ref})
	}
	return c
}

// deleteWithConversationScores deletes a whole project with scores of conversations and purges it.
func (f *suite) deleteWithConversationScores(t *testing.T) {
	gone, kept := f.newScoredConversation(t, "Scored and deleted"), f.newScoredConversation(t, "Scored and kept")
	keptRows := harness.ScoreRows(t, kept.tenant)
	keptList := harness.ListScores(t, f.s, f.owner(), kept.tenant)
	harness.Equal(t, "current scores of the other project", len(keptList), 1)

	harness.API(t, f.s, f.owner(), http.MethodDelete, path(gone.tenant.ProjectID, ""), nil).RequireStatus(t, http.StatusOK)
	harness.API(t, f.s, f.owner(), http.MethodPost, path(gone.tenant.ProjectID, "/purge"), map[string]any{}).RequireStatus(t, http.StatusOK)
	harness.RunTaskUntil(t, f.s, harness.TaskPurgeSweep, func() bool {
		_, exists := harness.FindProjectRow(t, gone.tenant.ProjectID)
		return !exists
	}, 0)

	for _, table := range []string{"score", "score_config"} {
		harness.Equal(t, table+" rows of the deleted project",
			harness.One[int](t, `select count(*)::int from `+table+` where project_id = $1`, gone.tenant.ProjectID), 0)
	}
	harness.AssertCode(t, harness.API(t, f.s, f.owner(), http.MethodGet, f.scoresRoute(gone)+"?conversationRef="+gone.ref, nil),
		http.StatusNotFound, "NOT_FOUND")

	harness.Equal(t, "score rows of the other project", harness.ScoreRows(t, kept.tenant), keptRows)
	harness.Equal(t, "scores of the other project read back", harness.ListScores(t, f.s, f.owner(), kept.tenant), keptList)
}
