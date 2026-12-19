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
	t       *testing.T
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
	seedRow, ok := harness.FindProjectRow(t, f.w.A.Tenant.ProjectID)
	if !ok {
		t.Fatal("the seeded project has no row")
	}
	l := &lifecycle{suite: f, t: t, owner: f.owner(), admin: f.w.A.As(harness.RoleAdmin), tenantA: f.w.A.Tenant,
		bBefore: harness.SnapshotTenant(t, f.w.B.Tenant.TenantID), seedRow: seedRow}
	l.create()
	l.nameConflict()
	l.renaming()
	l.settings()
	l.keysAndData()
	l.deleteImpactAndEarlyDelete()
	l.deleteProject()
	l.readBackDeleted()
	l.restore()
	l.deleteAgainAndPurge()
	l.sweep()
}

// p is the route of the project under test.
func (l *lifecycle) p(suffix string) string { return path(l.project.ID, suffix) }

func (l *lifecycle) do(cred harness.Credential, method, route string, body any) harness.Resp {
	return l.call(l.t, cred, method, route, body)
}

// ingest posts one span with the key and returns the HTTP status.
func (l *lifecycle) ingest(secret string) int {
	return harness.PostTraces(l.t, l.s, secret, harness.SimpleTraceBody("projects-it", 1)).Status
}

func (l *lifecycle) assertIngest(secret string, want int, what string) {
	l.t.Helper()
	harness.AssertEqual(l.t, l.ingest(secret), want, "ingest status with "+what)
}

// assertOthersUnchanged checks the project of the world and the other tenant.
func (l *lifecycle) assertOthersUnchanged() {
	l.t.Helper()
	row, _ := harness.FindProjectRow(l.t, l.tenantA.ProjectID)
	harness.AssertEqual(l.t, row, l.seedRow, "the other project of the organization")
	harness.AssertUnchanged(l.t, l.w.B.Tenant.TenantID, l.bBefore)
}

func (l *lifecycle) auditCount() int {
	return harness.One[int](l.t, `select count(*)::int from purge_audit where tenant_id = $1`, l.tenantA.TenantID)
}

// projectAudit lists the audit rows of the event that are about the project itself (not one of its environments).
func (l *lifecycle) projectAudit(event string) []harness.AuditRow {
	var out []harness.AuditRow
	for _, r := range harness.PurgeAudit(l.t, l.project.ID, "", event) {
		if r.Scope == "project" {
			out = append(out, r)
		}
	}
	return out
}

func (l *lifecycle) envList() []string {
	r := l.do(l.owner, http.MethodGet, l.p("/environments"), nil).RequireStatus(l.t, http.StatusOK)
	r.ValidateContract(l.t)
	var ids []string
	for _, e := range harness.Decode[[]harness.Environment](l.t, r) {
		ids = append(ids, e.ID)
	}
	return ids
}

func (l *lifecycle) pending() []harness.PendingDeletion {
	return harness.ListPending(l.t, l.s, l.owner, l.project.ID)
}

func (l *lifecycle) impact(suffix string) harness.DeleteImpact {
	return harness.GetImpact(l.t, l.s, l.owner, l.p(suffix))
}

// assertProject checks the identity fields of a project body against what the test knows.
func (l *lifecycle) assertProject(p harness.Project, name, slug string) {
	l.t.Helper()
	harness.AssertEqual(l.t, p.TenantID, l.tenantA.TenantID, "tenantId")
	harness.AssertEqual(l.t, p.Name, name, "name")
	harness.AssertEqual(l.t, p.Slug, slug, "slug")
	harness.AssertEqual(l.t, p.Kind, "standard", "kind")
}

func (l *lifecycle) create() {
	t := l.t
	auditBefore := l.auditCount()
	r := l.do(l.owner, http.MethodPost, harness.ProjectsPath, map[string]any{"name": "  Alpha Project  "}).RequireStatus(t, http.StatusOK)
	r.ValidateContract(t)
	l.project = harness.Decode[harness.Project](t, r)
	l.assertProject(l.project, "Alpha Project", "alpha-project")
	harness.AssertEqual(t, l.project.StoreText, true, "storeText")
	harness.AssertEqual(t, l.project.DeletedAt, nil, "deletedAt")
	// No plan limit: the default text retention is 30 days.
	harness.AssertEqual(t, l.project.TextRetentionDays, 30, "textRetentionDays")

	row, ok := harness.FindProjectRow(t, l.project.ID)
	if !ok {
		t.Fatal("the created project has no row")
	}
	l.row = row
	harness.AssertEqual(t, row.TenantID, l.tenantA.TenantID, "row tenant")
	harness.AssertEqual(t, [3]string{row.Name, row.Slug, row.Kind}, [3]string{"Alpha Project", "alpha-project", "standard"}, "row identity")
	harness.AssertEqual(t, row.StoreText, true, "row store_text")
	harness.AssertEqual(t, row.DeletedAt, nil, "row deleted_at")
	harness.AssertEqual(t, harness.ISOTime(row.CreatedAt), l.project.CreatedAt, "createdAt")
	harness.AssertEqual(t, row.TextRetentionDays, 30, "row text_retention_days")

	l.assertDefaultEnvironments()
	harness.AssertEqual(t, len(harness.KeyRowsOf(t, l.project.ID, "")), 0, "api keys of a new project")
	harness.AssertEqual(t, l.auditCount(), auditBefore, "purge_audit rows")
	l.assertOthersUnchanged()

	listed := l.listProjects(t, l.owner)
	harness.AssertEqual(t, listed[0], l.project, "first project of the list")
	if !slices.ContainsFunc(listed, func(p harness.Project) bool { return p.ID == l.tenantA.ProjectID }) {
		t.Errorf("the list does not hold the project of the world")
	}
	harness.AssertEqual(t, l.getProject(t, l.owner, l.project.ID), l.project, "project read back")
}

// assertDefaultEnvironments checks the three environments a project is created with, in the database and in the list.
func (l *lifecycle) assertDefaultEnvironments() {
	t := l.t
	envs := harness.EnvRowsOf(t, l.project.ID)
	var names [][2]string
	created := map[time.Time]bool{}
	for _, e := range envs {
		names = append(names, [2]string{e.Name, e.Slug})
		created[e.CreatedAt] = true
		harness.AssertEqual(t, e.TenantID, l.tenantA.TenantID, "environment tenant")
		harness.AssertEqual(t, e.DeletedAt, nil, "environment deleted_at")
		harness.AssertEqual(t, e.LedgerRetentionDays, nil, "environment ledger_retention_days")
		harness.AssertEqual(t, e.IgnoredAttributes, map[string]any{}, "environment ignored_attributes")
	}
	harness.AssertEqual(t, names, [][2]string{{"Development", "dev"}, {"Staging", "staging"}, {"Production", "prod"}}, "environments")
	harness.AssertEqual(t, len(created), 3, "distinct creation times")
	l.dev, l.staging, l.prod = envs[0], envs[1], envs[2]

	r := l.do(l.owner, http.MethodGet, l.p("/environments"), nil).RequireStatus(t, http.StatusOK)
	r.ValidateContract(t)
	var slugs []string
	for _, e := range harness.Decode[[]harness.Environment](t, r) {
		slugs = append(slugs, e.Slug)
	}
	harness.AssertEqual(t, slugs, []string{"dev", "staging", "prod"}, "environment slugs")
	harness.AssertEqual(t, l.envList(), []string{l.dev.ID, l.staging.ID, l.prod.ID}, "environment ids")
	for _, e := range envs {
		s := l.do(l.owner, http.MethodGet, l.p("/environments/"+e.ID+"/settings"), nil).RequireStatus(t, http.StatusOK)
		s.ValidateContract(t)
		harness.AssertEqual(t, s.Map(t), map[string]any{"ledgerRetentionDays": nil}, "environment settings")
	}
}

func (l *lifecycle) nameConflict() {
	before := countProjects(l.t, l.tenantA.TenantID)
	harness.AssertErrorCode(l.t, l.do(l.owner, http.MethodPost, harness.ProjectsPath, map[string]any{"name": "Alpha Project"}), http.StatusConflict, "CONFLICT")
	harness.AssertEqual(l.t, countProjects(l.t, l.tenantA.TenantID), before, "projects after a name conflict")
}

// rename PATCHes the name and returns the project, checked against the contract.
func (l *lifecycle) rename(name string) harness.Project {
	r := l.do(l.owner, http.MethodPatch, l.p(""), map[string]any{"name": name}).RequireStatus(l.t, http.StatusOK)
	r.ValidateContract(l.t)
	return harness.Decode[harness.Project](l.t, r)
}

// renaming checks that the slug is stable and that a rename needs no unique name.
func (l *lifecycle) renaming() {
	t := l.t
	renamed := l.rename("  Alpha Renamed ")
	want := l.project
	want.Name = "Alpha Renamed"
	harness.AssertEqual(t, renamed, want, "renamed project")
	wantRow := l.row
	wantRow.Name = "Alpha Renamed"
	row, _ := harness.FindProjectRow(t, l.project.ID)
	harness.AssertEqual(t, row, wantRow, "renamed row")
	for _, e := range harness.EnvRowsOf(t, l.project.ID) {
		harness.AssertEqual(t, e.DeletedAt, nil, "environment deleted_at after a rename")
	}
	// another project may already hold the name: the rename succeeds
	dup := l.rename("world-a")
	harness.AssertEqual(t, [2]string{dup.Name, dup.Slug}, [2]string{"world-a", "alpha-project"}, "rename to a taken name")
	harness.AssertEqual(t, l.rename("Alpha Renamed").Slug, "alpha-project", "slug after renaming back")
	got := l.getProject(t, l.owner, l.project.ID)
	harness.AssertEqual(t, [2]string{got.Name, got.Slug}, [2]string{"Alpha Renamed", "alpha-project"}, "project read back")
	l.row = wantRow
}

// settings checks that only the given fields change.
func (l *lifecycle) settings() {
	t := l.t
	patch := func(body map[string]any) map[string]any {
		r := l.do(l.owner, http.MethodPatch, l.p("/settings"), body).RequireStatus(t, http.StatusOK)
		r.ValidateContract(t)
		return r.Map(t)
	}
	harness.AssertEqual(t, patch(map[string]any{"storeText": false, "textRetentionDays": 10}),
		map[string]any{"storeText": false, "textRetentionDays": float64(10)}, "settings")
	row, _ := harness.FindProjectRow(t, l.project.ID)
	harness.AssertEqual(t, [4]any{row.StoreText, row.TextRetentionDays, row.Name, row.Slug},
		[4]any{false, 10, "Alpha Renamed", "alpha-project"}, "settings row")
	harness.AssertEqual(t, patch(map[string]any{"storeText": true}),
		map[string]any{"storeText": true, "textRetentionDays": float64(10)}, "settings after a partial patch")
	got := l.getProject(t, l.owner, l.project.ID)
	harness.AssertEqual(t, [2]any{got.StoreText, got.TextRetentionDays}, [2]any{true, 10}, "project read back")
	harness.AssertEqual(t, len(harness.EnvRowsOf(t, l.project.ID)), 3, "environments")
}

// keysAndData mints the keys (dev has an active one and one revoked by hand, prod and staging one each) and ingests.
func (l *lifecycle) keysAndData() {
	t := l.t
	mint := func(env harness.EnvRow, name string) harness.MintedSecret {
		return harness.MintAPIKey(t, l.s, l.owner, l.project.ID, env.ID, name)
	}
	l.devKey, l.handKey = mint(l.dev, "dev-key"), mint(l.dev, "dev-hand")
	l.prodKey, l.stagingKey = mint(l.prod, "prod-key"), mint(l.staging, "staging-key")
	l.do(l.owner, http.MethodPost, l.p("/environments/"+l.dev.ID+"/api-keys/"+l.handKey.ID+"/revoke"), map[string]any{}).RequireStatus(t, http.StatusOK)
	l.assertIngest(l.prodKey.Secret, http.StatusOK, "the prod key")
	revoked := l.keyRevokedAt(l.handKey.ID)
	if revoked == nil {
		t.Fatal("the key revoked by hand has no revoked_at")
	}
	l.handRevokedAt = *revoked
}

// keyRevokedAt is the revoked_at of the key, nil when it is active.
func (l *lifecycle) keyRevokedAt(id string) *time.Time {
	for _, k := range harness.KeyRowsOf(l.t, l.project.ID, "") {
		if k.ID == id {
			return k.RevokedAt
		}
	}
	l.t.Fatalf("no api_key row %s", id)
	return nil
}

// assertRevokedAt checks the revoked_at of the key: nil when want is nil, else the same instant.
func (l *lifecycle) assertRevokedAt(id string, want *time.Time, what string) {
	l.t.Helper()
	harness.AssertSameInstant(l.t, l.keyRevokedAt(id), want, what)
}

func (l *lifecycle) envDeletedAt(id string) *time.Time {
	row, ok := harness.FindEnvRow(l.t, id)
	if !ok {
		l.t.Fatalf("no environment row %s", id)
	}
	return row.DeletedAt
}

// assertDeletedAt checks the deleted_at of the environment: nil when want is nil, else the same instant.
func (l *lifecycle) assertDeletedAt(id string, want *time.Time, what string) {
	l.t.Helper()
	harness.AssertSameInstant(l.t, l.envDeletedAt(id), want, what)
}

// deleteImpactAndEarlyDelete reads the impact of deleting the live project, then deletes `staging` on its own.
func (l *lifecycle) deleteImpactAndEarlyDelete() {
	t := l.t
	impact := l.impact("/delete-impact")
	harness.AssertEqual(t, impact.Projects, (*int)(nil), "impact projects")
	if impact.Environments == nil || *impact.Environments != 3 || impact.ActiveAPIKeys != 3 {
		t.Errorf("impact = %+v, want 3 environments and 3 active keys", impact)
	}
	if impact.Spans <= 0 || impact.LastIngestAt == nil {
		t.Errorf("impact = %+v, want spans and a last ingest", impact)
	}
	l.do(l.owner, http.MethodDelete, l.p("/environments/"+l.staging.ID), nil).RequireStatus(t, http.StatusOK)
	at := l.envDeletedAt(l.staging.ID)
	if at == nil {
		t.Fatal("staging was not marked deleted")
	}
	l.stagingDeletedAt = *at
}

func (l *lifecycle) deleteProject() {
	t := l.t
	r := l.do(l.owner, http.MethodDelete, l.p(""), nil).RequireStatus(t, http.StatusOK)
	r.ValidateContract(t)
	result := harness.Decode[harness.DeleteResult](t, r)
	harness.AssertEqual(t, result.GraceDays, harness.GraceDays, "graceDays")
	row, _ := harness.FindProjectRow(t, l.project.ID)
	if row.DeletedAt == nil {
		t.Fatal("the project is not marked deleted")
	}
	l.deletedAt = *row.DeletedAt
	harness.AssertEqual(t, harness.ParseISO(t, result.PurgeAfter).UnixMilli(), l.deletedAt.UnixMilli()+harness.GraceMillis, "purgeAfter")
	// environments: the live ones take the time of the project, the one deleted earlier keeps its own
	l.assertDeletedAt(l.dev.ID, &l.deletedAt, "dev")
	l.assertDeletedAt(l.prod.ID, &l.deletedAt, "prod")
	l.assertDeletedAt(l.staging.ID, &l.stagingDeletedAt, "staging")
	// keys: revoked with the project, except the one revoked by hand and the one of staging
	l.assertRevokedAt(l.devKey.ID, &l.deletedAt, "dev key")
	l.assertRevokedAt(l.prodKey.ID, &l.deletedAt, "prod key")
	l.assertRevokedAt(l.handKey.ID, &l.handRevokedAt, "hand-revoked key")
	l.assertRevokedAt(l.stagingKey.ID, &l.stagingDeletedAt, "staging key")
	// audit: one `requested` row of the project, by the owner
	requested := l.projectAudit("requested")
	harness.AssertEqual(t, len(requested), 1, "requested audit rows of the project")
	harness.AssertEqual(t, requested[0].EnvironmentID, (*string)(nil), "audit environment")
	harness.AssertEqual(t, deref(requested[0].RequestedBy), l.w.A.UserIDs[harness.RoleOwner], "audit requested_by")
	harness.AssertSameInstant(t, requested[0].RequestedAt, &l.deletedAt, "audit requested_at")
	l.assertOthersUnchanged()
	l.assertIngest(l.tenantA.Secret, http.StatusOK, "the key of the other project")
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// readBackDeleted checks what the API says about a project that waits for its purge.
func (l *lifecycle) readBackDeleted() {
	t := l.t
	for _, route := range []string{"", "/environments", "/delete-impact"} {
		harness.AssertErrorCode(t, l.do(l.owner, http.MethodGet, l.p(route), nil), http.StatusNotFound, "NOT_FOUND")
	}
	for _, p := range l.listProjects(t, l.owner) {
		if p.ID == l.project.ID {
			t.Error("the list holds the deleted project")
		}
	}
	l.assertIngest(l.devKey.Secret, http.StatusUnauthorized, "the revoked dev key")
	l.assertIngest(l.prodKey.Secret, http.StatusUnauthorized, "the revoked prod key")

	pending := l.pending()
	ids := map[string]bool{}
	for _, e := range pending {
		ids[e.ID] = true
		harness.AssertEqual(t, harness.ParseISO(t, e.PurgeAfter).UnixMilli(), harness.ParseISO(t, e.DeletedAt).UnixMilli()+harness.GraceMillis, "purgeAfter of "+e.ID)
	}
	harness.AssertEqual(t, ids, map[string]bool{l.dev.ID: true, l.staging.ID: true, l.prod.ID: true}, "pending environments")
	last := pending[len(pending)-1]
	harness.AssertEqual(t, [3]any{last.ID, last.DeletedAt, last.Purging}, [3]any{l.staging.ID, harness.ISOTime(l.stagingDeletedAt), false}, "last pending environment")

	// every deleted environment counts; the keys are those revoked at the time of the project
	impact := l.impact("/pending-impact")
	if impact.Projects != nil || impact.Environments == nil || *impact.Environments != 3 || impact.ActiveAPIKeys != 2 {
		t.Errorf("pending impact = %+v, want 3 environments and 2 keys", impact)
	}
	// a second delete is a 404 and writes no audit row
	harness.AssertErrorCode(t, l.do(l.owner, http.MethodDelete, l.p(""), nil), http.StatusNotFound, "NOT_FOUND")
	harness.AssertEqual(t, len(l.projectAudit("requested")), 1, "requested audit rows after a second delete")
}

// restore brings back what this delete took, nothing else.
func (l *lifecycle) restore() {
	t := l.t
	r := l.do(l.admin, http.MethodPost, l.p("/restore"), map[string]any{}).RequireStatus(t, http.StatusOK)
	r.ValidateContract(t)
	harness.AssertEqual(t, r.Map(t), map[string]any{"restored": true}, "restore result")
	row, _ := harness.FindProjectRow(t, l.project.ID)
	harness.AssertEqual(t, row.DeletedAt, (*time.Time)(nil), "project deleted_at")
	l.assertDeletedAt(l.dev.ID, nil, "dev")
	l.assertDeletedAt(l.prod.ID, nil, "prod")
	l.assertDeletedAt(l.staging.ID, &l.stagingDeletedAt, "staging")
	l.assertRevokedAt(l.devKey.ID, nil, "dev key")
	l.assertRevokedAt(l.prodKey.ID, nil, "prod key")
	l.assertRevokedAt(l.handKey.ID, &l.handRevokedAt, "hand-revoked key")
	l.assertRevokedAt(l.stagingKey.ID, &l.stagingDeletedAt, "staging key")
	cancelled := harness.PurgeAudit(t, l.project.ID, "", "cancelled")
	harness.AssertEqual(t, len(cancelled), 1, "cancelled audit rows")
	harness.AssertEqual(t, [3]any{cancelled[0].Scope, cancelled[0].EnvironmentID, deref(cancelled[0].RequestedBy)},
		[3]any{"project", (*string)(nil), l.w.A.UserIDs[harness.RoleAdmin]}, "cancelled audit row")
	harness.AssertEqual(t, len(l.projectAudit("requested")), 1, "requested audit rows after the restore")

	// read back
	got := l.getProject(t, l.owner, l.project.ID)
	harness.AssertEqual(t, [2]any{got.ID, got.DeletedAt}, [2]any{l.project.ID, (*string)(nil)}, "project read back")
	if !slices.ContainsFunc(l.listProjects(t, l.owner), func(p harness.Project) bool { return p.ID == l.project.ID }) {
		t.Error("the list does not hold the restored project")
	}
	harness.AssertEqual(t, l.envList(), []string{l.dev.ID, l.prod.ID}, "environments after the restore")
	var pendingIDs []string
	for _, e := range l.pending() {
		pendingIDs = append(pendingIDs, e.ID)
	}
	harness.AssertEqual(t, pendingIDs, []string{l.staging.ID}, "pending environments after the restore")
	l.assertIngest(l.prodKey.Secret, http.StatusOK, "the restored prod key")
	l.assertIngest(l.devKey.Secret, http.StatusOK, "the restored dev key")
	l.assertIngest(l.handKey.Secret, http.StatusUnauthorized, "the key revoked by hand")
	l.assertIngest(l.stagingKey.Secret, http.StatusUnauthorized, "the staging key")
	// restoring again: no longer pending, nothing is written
	harness.AssertErrorCode(t, l.do(l.owner, http.MethodPost, l.p("/restore"), map[string]any{}), http.StatusNotFound, "NOT_FOUND")
	harness.AssertEqual(t, len(harness.PurgeAudit(t, l.project.ID, "", "cancelled")), 1, "cancelled audit rows after a second restore")
}

// deleteAgainAndPurge deletes the project again and asks to purge it now.
func (l *lifecycle) deleteAgainAndPurge() {
	t := l.t
	l.do(l.owner, http.MethodDelete, l.p(""), nil).RequireStatus(t, http.StatusOK)
	r := l.do(l.admin, http.MethodPost, l.p("/purge"), map[string]any{}).RequireStatus(t, http.StatusOK)
	r.ValidateContract(t)
	harness.AssertEqual(t, r.Map(t), map[string]any{"purging": true}, "purge result")
	expedited := l.projectAudit("expedited")
	harness.AssertEqual(t, len(expedited), 1, "expedited audit rows")
	harness.AssertEqual(t, [3]any{expedited[0].Scope, expedited[0].EnvironmentID, deref(expedited[0].RequestedBy)},
		[3]any{"project", (*string)(nil), l.w.A.UserIDs[harness.RoleAdmin]}, "expedited audit row")

	// The purge runs in the background and may finish before these reads. While the project exists the restore is
	// refused (409) and its environments say `purging`; once the sweep removed it the restore is a 404 or a 409.
	// The sweep itself is asserted afterwards in any case.
	lateRestore := l.do(l.owner, http.MethodPost, l.p("/restore"), map[string]any{})
	latePending := l.pending()
	latePendingImpact := l.do(l.owner, http.MethodGet, l.p("/pending-impact"), nil)
	if _, exists := harness.FindProjectRow(t, l.project.ID); exists {
		harness.AssertErrorCode(t, lateRestore, http.StatusConflict, "CONFLICT")
		for _, e := range latePending {
			if !e.Purging {
				t.Errorf("environment %s is not purging", e.ID)
			}
		}
		harness.AssertEqual(t, latePendingImpact.Status, http.StatusOK, "pending-impact while purging")
	} else if lateRestore.Status != http.StatusNotFound && lateRestore.Status != http.StatusConflict {
		t.Errorf("late restore -> %d, want 404 or 409", lateRestore.Status)
	}
	harness.AssertErrorCode(t, l.do(l.owner, http.MethodGet, l.p(""), nil), http.StatusNotFound, "NOT_FOUND")
}

// sweep runs the purge job and checks what it removed and what it left.
func (l *lifecycle) sweep() {
	t := l.t
	harness.RunTaskUntil(t, l.s, harness.TaskPurgeSweep, func() bool {
		_, exists := harness.FindProjectRow(t, l.project.ID)
		return !exists
	}, 0)
	harness.AssertEqual(t, len(harness.EnvRowsOf(t, l.project.ID)), 0, "environments after the purge")
	harness.AssertEqual(t, len(harness.KeyRowsOf(t, l.project.ID, "")), 0, "keys after the purge")
	purged := harness.PurgeAudit(t, l.project.ID, "", "purged")
	if len(purged) == 0 {
		t.Fatal("no purged audit row")
	}
	harness.AssertEqual(t, slices.ContainsFunc(purged, func(r harness.AuditRow) bool { return r.Scope == "project" && r.Complete }), true, "a complete project row")
	l.assertEnvironmentsPurged(purged)
	events := 0
	for _, r := range purged {
		events += r.RowCounts["evidence_event"]
	}
	if events == 0 {
		t.Error("the purge removed no evidence_event rows")
	}
	// the audit of the earlier steps stays: staging on its own, the project, and the project after the restore
	harness.AssertEqual(t, len(harness.PurgeAudit(t, l.project.ID, "", "requested")), 3, "requested audit rows")
	harness.AssertEqual(t, len(harness.PurgeAudit(t, l.project.ID, "", "cancelled")), 1, "cancelled audit rows")
	harness.AssertEqual(t, len(harness.PurgeAudit(t, l.project.ID, "", "expedited")), 1, "expedited audit rows")
	for _, c := range []struct{ method, suffix string }{{http.MethodGet, ""}, {http.MethodGet, "/pending-impact"}, {http.MethodPost, "/purge"}, {http.MethodPost, "/restore"}} {
		var body any
		if c.method == http.MethodPost {
			body = map[string]any{}
		}
		harness.AssertErrorCode(t, l.do(l.owner, c.method, l.p(c.suffix), body), http.StatusNotFound, "NOT_FOUND")
	}
	l.assertOthersUnchanged()
	l.assertIngest(l.tenantA.Secret, http.StatusOK, "the key of the other project")
}

// assertEnvironmentsPurged checks that the purge of every environment finished, on the request of the owner.
func (l *lifecycle) assertEnvironmentsPurged(purged []harness.AuditRow) {
	t := l.t
	owner := l.w.A.UserIDs[harness.RoleOwner]
	for _, e := range []harness.EnvRow{l.dev, l.staging, l.prod} {
		var rows []harness.AuditRow
		for _, r := range purged {
			if r.EnvironmentID != nil && *r.EnvironmentID == e.ID {
				rows = append(rows, r)
				harness.AssertEqual(t, deref(r.RequestedBy), owner, "purged requested_by of "+e.Slug)
			}
		}
		if len(rows) == 0 || !rows[len(rows)-1].Complete {
			t.Errorf("the purge of %s is not complete: %+v", e.Slug, rows)
		}
	}
}
