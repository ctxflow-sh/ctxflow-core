//go:build integration

package environments

import (
	"net/http"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// lifecycle is the state of the one long case of the environment routes.
type lifecycle struct {
	*suite
	t       *testing.T
	owner   harness.Credential
	tenantA harness.Tenant
	bBefore harness.TenantSnapshot
	project harness.Project
	// defaults are the environments the project was created with, and projectJSON its row as JSON, before any step.
	defaults    []harness.EnvRow
	defaultKeys [][]harness.KeyRow
	projectJSON string

	env harness.Environment
	row harness.EnvRow
	// the keys: one that stays active and one revoked by hand.
	key, hand                harness.MintedSecret
	handRevokedAt, deletedAt time.Time
}

func (f *suite) lifecycle(t *testing.T) {
	p, defaults := f.newProject(t, "Env Lifecycle")
	l := &lifecycle{suite: f, t: t, owner: f.owner(), tenantA: f.w.A.Tenant, project: p, defaults: defaults,
		bBefore: harness.SnapshotTenant(t, f.w.B.Tenant.TenantID), projectJSON: projectJSON(t, p.ID)}
	l.create()
	l.nameConflict()
	l.rename()
	l.settings()
	l.keysAndData()
	l.deleteEnvironment()
	l.readBackDeleted()
	l.restore()
	l.deleteAgainAndPurge()
	l.sweep()
}

// projectJSON is the row of the project as JSON text: the whole row, to show that no step changed it.
func projectJSON(t *testing.T, id string) string {
	t.Helper()
	return harness.One[string](t, `select to_jsonb(p)::text from project p where id = $1`, id)
}

func (l *lifecycle) path(suffix string) string { return base(l.project.ID) + "/" + l.env.ID + suffix }

func (l *lifecycle) do(cred harness.Credential, method, route string, body any) harness.Resp {
	return l.call(l.t, cred, method, route, body)
}

// assertOthersUnchanged checks the sibling environments, their keys, the project and the other tenant.
func (l *lifecycle) assertOthersUnchanged(withKeys bool) {
	l.t.Helper()
	var siblings []harness.EnvRow
	for _, e := range harness.EnvRowsOf(l.t, l.project.ID) {
		if e.ID != l.env.ID {
			siblings = append(siblings, e)
		}
	}
	harness.AssertEqual(l.t, siblings, l.defaults, "sibling environments")
	if withKeys {
		harness.AssertEqual(l.t, l.keysOfDefaults(), l.defaultKeys, "keys of the sibling environments")
	}
	harness.AssertEqual(l.t, projectJSON(l.t, l.project.ID), l.projectJSON, "project row")
	harness.AssertUnchanged(l.t, l.w.B.Tenant.TenantID, l.bBefore)
}

func (l *lifecycle) keysOfDefaults() [][]harness.KeyRow {
	var out [][]harness.KeyRow
	for _, e := range l.defaults {
		out = append(out, harness.KeyRowsOf(l.t, l.project.ID, e.ID))
	}
	return out
}

func (l *lifecycle) keyRevokedAt(id string) *time.Time {
	for _, k := range harness.KeyRowsOf(l.t, l.project.ID, l.env.ID) {
		if k.ID == id {
			return k.RevokedAt
		}
	}
	l.t.Fatalf("no api_key row %s", id)
	return nil
}

func (l *lifecycle) assertRevokedAt(id string, want *time.Time, what string) {
	l.t.Helper()
	harness.AssertSameInstant(l.t, l.keyRevokedAt(id), want, what)
}

func (l *lifecycle) settingsBody(cred harness.Credential) harness.Resp {
	return l.do(cred, http.MethodGet, l.path("/settings"), nil)
}

func (l *lifecycle) assertRetention(want any, what string) {
	l.t.Helper()
	r := l.settingsBody(l.owner).RequireStatus(l.t, http.StatusOK)
	r.ValidateContract(l.t)
	harness.AssertEqual(l.t, r.Map(l.t), map[string]any{"ledgerRetentionDays": want}, what)
}

func (l *lifecycle) patchRetention(days any) map[string]any {
	r := l.do(l.owner, http.MethodPatch, l.path("/settings"), map[string]any{"ledgerRetentionDays": days}).RequireStatus(l.t, http.StatusOK)
	r.ValidateContract(l.t)
	return r.Map(l.t)
}

// create checks that a member may create an environment, and what it writes.
func (l *lifecycle) create() {
	t := l.t
	l.env = environment(t, l.create2("  Qa  "))
	e := l.env
	harness.AssertEqual(t, [4]string{e.TenantID, e.ProjectID, e.Name, e.Slug}, [4]string{l.tenantA.TenantID, l.project.ID, "Qa", "qa"}, "environment identity")
	harness.AssertEqual(t, [2]any{e.DeletedAt, e.LedgerRetentionDays}, [2]any{(*string)(nil), (*int)(nil)}, "environment retention")
	harness.AssertEqual(t, e.IgnoredAttributes, map[string]any{}, "ignoredAttributes")
	row, ok := harness.FindEnvRow(t, e.ID)
	if !ok {
		t.Fatal("the created environment has no row")
	}
	l.row = row
	harness.AssertEqual(t, [4]string{row.TenantID, row.ProjectID, row.Name, row.Slug}, [4]string{l.tenantA.TenantID, l.project.ID, "Qa", "qa"}, "row identity")
	harness.AssertEqual(t, [3]any{row.DeletedAt, row.LedgerRetentionDays, row.IgnoredAttributes}, [3]any{(*time.Time)(nil), (*int)(nil), map[string]any{}}, "row defaults")
	harness.AssertEqual(t, harness.ISOTime(row.CreatedAt), e.CreatedAt, "createdAt")
	l.assertOthersUnchanged(false)
	harness.AssertEqual(t, len(harness.KeyRowsOf(t, l.project.ID, e.ID)), 0, "keys of a new environment")
	l.defaultKeys = l.keysOfDefaults()

	// read back: oldest first
	listed := l.list(t, l.owner, l.project.ID)
	var slugs []string
	for _, x := range listed {
		slugs = append(slugs, x.Slug)
	}
	harness.AssertEqual(t, slugs, []string{"dev", "staging", "prod", "qa"}, "environment slugs")
	last := listed[len(listed)-1]
	harness.AssertEqual(t, [5]string{last.ID, last.ProjectID, last.Name, last.Slug, last.CreatedAt}, [5]string{e.ID, l.project.ID, "Qa", "qa", e.CreatedAt}, "last listed environment")
	l.assertRetention(nil, "settings of a new environment")
}

// create2 creates an environment of the project as a member.
func (l *lifecycle) create2(name string) harness.Resp {
	return l.suite.create(l.t, l.w.A.As(harness.RoleMember), l.project.ID, name)
}

func (l *lifecycle) nameConflict() {
	before := harness.EnvRowsOf(l.t, l.project.ID)
	harness.AssertErrorCode(l.t, l.suite.create(l.t, l.owner, l.project.ID, "QA"), http.StatusConflict, "CONFLICT")
	harness.AssertErrorCode(l.t, l.suite.create(l.t, l.owner, l.project.ID, "Qa"), http.StatusConflict, "CONFLICT")
	harness.AssertEqual(l.t, harness.EnvRowsOf(l.t, l.project.ID), before, "environments after name conflicts")
}

// rename checks that an admin renames and the slug stays.
func (l *lifecycle) rename() {
	t := l.t
	r := l.do(l.w.A.As(harness.RoleAdmin), http.MethodPatch, l.path(""), map[string]any{"name": " Quality "})
	renamed := environment(t, r)
	want := l.env
	want.Name = "Quality"
	harness.AssertEqual(t, renamed, want, "renamed environment")
	wantRow := l.row
	wantRow.Name = "Quality"
	row, _ := harness.FindEnvRow(t, l.env.ID)
	harness.AssertEqual(t, row, wantRow, "renamed row")
	for _, e := range l.list(t, l.owner, l.project.ID) {
		if e.ID == l.env.ID {
			harness.AssertEqual(t, [2]string{e.Name, e.Slug}, [2]string{"Quality", "qa"}, "listed environment")
		}
	}
	l.row = wantRow
	l.assertOthersUnchanged(false)
}

func (l *lifecycle) settings() {
	t := l.t
	harness.AssertEqual(t, l.patchRetention(30), map[string]any{"ledgerRetentionDays": float64(30)}, "settings")
	row, _ := harness.FindEnvRow(t, l.env.ID)
	harness.AssertEqual(t, row.LedgerRetentionDays, ptr(30), "row ledger_retention_days")
	l.assertRetention(float64(30), "settings read back")
	harness.AssertEqual(t, l.patchRetention(nil), map[string]any{"ledgerRetentionDays": nil}, "settings reset")
	row, _ = harness.FindEnvRow(t, l.env.ID)
	harness.AssertEqual(t, row, l.row, "row after the reset")
}

func ptr[T any](v T) *T { return &v }

// keysAndData mints a key and one revoked by hand, ingests with the key and reads the impact.
func (l *lifecycle) keysAndData() {
	t := l.t
	l.key = harness.MintAPIKey(t, l.s, l.owner, l.project.ID, l.env.ID, "qa-key")
	l.hand = harness.MintAPIKey(t, l.s, l.owner, l.project.ID, l.env.ID, "qa-hand")
	l.do(l.owner, http.MethodPost, l.path("/api-keys/"+l.hand.ID+"/revoke"), map[string]any{}).RequireStatus(t, http.StatusOK)
	revoked := l.keyRevokedAt(l.hand.ID)
	if revoked == nil {
		t.Fatal("the key revoked by hand has no revoked_at")
	}
	l.handRevokedAt = *revoked
	harness.AssertEqual(t, l.ingest(t, l.key.Secret), http.StatusOK, "ingest with the key")
	impact := l.impact("/delete-impact")
	if impact.Projects != nil || impact.Environments != nil || impact.ActiveAPIKeys != 1 || impact.Spans <= 0 || impact.LastIngestAt == nil {
		t.Errorf("delete impact = %+v, want one active key, spans and a last ingest", impact)
	}
	l.defaultKeys = l.keysOfDefaults()
}

func (l *lifecycle) impact(suffix string) harness.DeleteImpact {
	return harness.GetImpact(l.t, l.s, l.owner, l.path(suffix))
}

func (l *lifecycle) pendingOf() []harness.PendingDeletion { return l.pending(l.t, l.project.ID) }

func (l *lifecycle) deleteEnvironment() {
	t := l.t
	r := l.do(l.owner, http.MethodDelete, l.path(""), nil).RequireStatus(t, http.StatusOK)
	r.ValidateContract(t)
	result := harness.Decode[harness.DeleteResult](t, r)
	harness.AssertEqual(t, result.GraceDays, harness.GraceDays, "graceDays")
	row, _ := harness.FindEnvRow(t, l.env.ID)
	if row.DeletedAt == nil {
		t.Fatal("the environment is not marked deleted")
	}
	l.deletedAt = *row.DeletedAt
	harness.AssertEqual(t, harness.ParseISO(t, result.PurgeAfter).UnixMilli(), l.deletedAt.UnixMilli()+harness.GraceMillis, "purgeAfter")
	l.assertRevokedAt(l.key.ID, &l.deletedAt, "key")
	l.assertRevokedAt(l.hand.ID, &l.handRevokedAt, "key revoked by hand")
	requested := harness.PurgeAudit(t, l.project.ID, l.env.ID, "requested")
	harness.AssertEqual(t, len(requested), 1, "requested audit rows")
	l.assertAuditRow(requested[0], l.w.A.UserIDs[harness.RoleOwner])
	harness.AssertSameInstant(t, requested[0].RequestedAt, &l.deletedAt, "audit requested_at")
	l.assertOthersUnchanged(true)
}

// assertAuditRow checks the scope, the project, the environment and the requester of an audit row.
func (l *lifecycle) assertAuditRow(r harness.AuditRow, requestedBy string) {
	l.t.Helper()
	harness.AssertEqual(l.t, [4]string{r.Scope, deref(r.ProjectID), deref(r.EnvironmentID), deref(r.RequestedBy)},
		[4]string{"environment", l.project.ID, l.env.ID, requestedBy}, "audit row")
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// readBackDeleted checks what the API says about an environment that waits for its purge.
func (l *lifecycle) readBackDeleted() {
	t := l.t
	harness.AssertEqual(t, l.listedIDs(t, l.project.ID), l.defaultIDs(), "listed environments")
	for _, c := range []struct {
		method, suffix string
		body           any
	}{{http.MethodGet, "/settings", nil}, {http.MethodGet, "/delete-impact", nil}, {http.MethodDelete, "", nil}, {http.MethodPatch, "", map[string]any{"name": "Zed"}}} {
		harness.AssertErrorCode(t, l.do(l.owner, c.method, l.path(c.suffix), c.body), http.StatusNotFound, "NOT_FOUND")
	}
	harness.AssertEqual(t, len(harness.PurgeAudit(t, l.project.ID, l.env.ID, "requested")), 1, "requested audit rows")
	harness.AssertEqual(t, l.pendingOf(), []harness.PendingDeletion{{
		ID: l.env.ID, Name: "Quality", DeletedAt: harness.ISOTime(l.deletedAt),
		PurgeAfter: harness.ISOTime(l.deletedAt.Add(harness.GraceMillis * time.Millisecond)), Purging: false,
	}}, "pending environments")
	impact := l.impact("/pending-impact")
	if impact.Environments != nil || impact.ActiveAPIKeys != 1 {
		t.Errorf("pending impact = %+v, want one key", impact)
	}
	harness.AssertEqual(t, l.ingest(t, l.key.Secret), http.StatusUnauthorized, "ingest with the revoked key")
	// the slug of a pending environment is still taken
	harness.AssertErrorCode(t, l.suite.create(t, l.owner, l.project.ID, "Qa"), http.StatusConflict, "CONFLICT")
}

func (l *lifecycle) defaultIDs() []string {
	var ids []string
	for _, e := range l.defaults {
		ids = append(ids, e.ID)
	}
	return ids
}

// restore checks that only the keys this delete revoked come back.
func (l *lifecycle) restore() {
	t := l.t
	r := l.do(l.owner, http.MethodPost, l.path("/restore"), map[string]any{}).RequireStatus(t, http.StatusOK)
	r.ValidateContract(t)
	harness.AssertEqual(t, r.Map(t), map[string]any{"restored": true}, "restore result")
	row, _ := harness.FindEnvRow(t, l.env.ID)
	harness.AssertEqual(t, row, l.row, "environment row after the restore")
	l.assertRevokedAt(l.key.ID, nil, "key")
	l.assertRevokedAt(l.hand.ID, &l.handRevokedAt, "key revoked by hand")
	cancelled := harness.PurgeAudit(t, l.project.ID, l.env.ID, "cancelled")
	harness.AssertEqual(t, len(cancelled), 1, "cancelled audit rows")
	l.assertAuditRow(cancelled[0], l.w.A.UserIDs[harness.RoleOwner])
	harness.AssertEqual(t, len(harness.PurgeAudit(t, l.project.ID, l.env.ID, "requested")), 1, "requested audit rows")
	l.assertOthersUnchanged(false)
	// read back
	harness.AssertEqual(t, l.listedIDs(t, l.project.ID), append(l.defaultIDs(), l.env.ID), "listed environments")
	l.settingsBody(l.owner).RequireStatus(t, http.StatusOK)
	harness.AssertEqual(t, len(l.pendingOf()), 0, "pending environments")
	harness.AssertEqual(t, l.ingest(t, l.key.Secret), http.StatusOK, "ingest with the restored key")
	harness.AssertEqual(t, l.ingest(t, l.hand.Secret), http.StatusUnauthorized, "ingest with the key revoked by hand")
	harness.AssertErrorCode(t, l.do(l.owner, http.MethodPost, l.path("/restore"), map[string]any{}), http.StatusNotFound, "NOT_FOUND")
	harness.AssertEqual(t, len(harness.PurgeAudit(t, l.project.ID, l.env.ID, "cancelled")), 1, "cancelled audit rows after a second restore")
}

func (l *lifecycle) deleteAgainAndPurge() {
	t := l.t
	l.do(l.owner, http.MethodDelete, l.path(""), nil).RequireStatus(t, http.StatusOK)
	r := l.do(l.owner, http.MethodPost, l.path("/purge"), map[string]any{}).RequireStatus(t, http.StatusOK)
	r.ValidateContract(t)
	harness.AssertEqual(t, r.Map(t), map[string]any{"purging": true}, "purge result")
	expedited := harness.PurgeAudit(t, l.project.ID, l.env.ID, "expedited")
	harness.AssertEqual(t, len(expedited), 1, "expedited audit rows")
	l.assertAuditRow(expedited[0], l.w.A.UserIDs[harness.RoleOwner])

	// The purge runs in the background and may finish before these reads. While the environment exists the restore is
	// refused (409) and the list says `purging`; once the sweep removed it the restore is a 404 or a 409.
	lateRestore := l.do(l.owner, http.MethodPost, l.path("/restore"), map[string]any{})
	latePending := l.pendingOf()
	if _, exists := harness.FindEnvRow(t, l.env.ID); exists {
		harness.AssertErrorCode(t, lateRestore, http.StatusConflict, "CONFLICT")
		if len(latePending) != 1 || latePending[0].ID != l.env.ID || !latePending[0].Purging {
			t.Errorf("pending environments = %+v, want only %s, purging", latePending, l.env.ID)
		}
	} else if lateRestore.Status != http.StatusNotFound && lateRestore.Status != http.StatusConflict {
		t.Errorf("late restore -> %d, want 404 or 409", lateRestore.Status)
	}
	l.assertOthersUnchanged(false)
}

func (l *lifecycle) sweep() {
	t := l.t
	harness.RunTaskUntil(t, l.s, harness.TaskPurgeSweep, func() bool {
		_, exists := harness.FindEnvRow(t, l.env.ID)
		return !exists
	}, 0)
	harness.AssertEqual(t, len(harness.KeyRowsOf(t, l.project.ID, l.env.ID)), 0, "keys after the purge")
	purged := harness.PurgeAudit(t, l.project.ID, l.env.ID, "purged")
	if len(purged) == 0 || !purged[len(purged)-1].Complete {
		t.Fatalf("the purge audit is not complete: %+v", purged)
	}
	events := 0
	for _, r := range purged {
		l.assertAuditRow(r, l.w.A.UserIDs[harness.RoleOwner])
		events += r.RowCounts["evidence_event"]
	}
	if events == 0 {
		t.Error("the purge removed no evidence_event rows")
	}
	harness.AssertEqual(t, len(harness.PurgeAudit(t, l.project.ID, l.env.ID, "requested")), 2, "requested audit rows")
	harness.AssertEqual(t, len(harness.PurgeAudit(t, l.project.ID, l.env.ID, "cancelled")), 1, "cancelled audit rows")
	harness.AssertEqual(t, len(harness.PurgeAudit(t, l.project.ID, l.env.ID, "expedited")), 1, "expedited audit rows")
	for _, c := range []struct {
		method, suffix string
		body           any
	}{{http.MethodGet, "/settings", nil}, {http.MethodGet, "/pending-impact", nil}, {http.MethodPost, "/purge", map[string]any{}}, {http.MethodPost, "/restore", map[string]any{}}} {
		harness.AssertErrorCode(t, l.do(l.owner, c.method, l.path(c.suffix), c.body), http.StatusNotFound, "NOT_FOUND")
	}
	harness.AssertEqual(t, len(l.pendingOf()), 0, "pending environments")
	harness.AssertEqual(t, harness.EnvRowsOf(t, l.project.ID), l.defaults, "environments after the purge")
	harness.AssertUnchanged(t, l.w.B.Tenant.TenantID, l.bBefore)
}
