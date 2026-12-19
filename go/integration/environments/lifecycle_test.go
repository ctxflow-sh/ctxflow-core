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
	l := &lifecycle{
		suite: f, owner: f.owner(), tenantA: f.w.A.Tenant, project: p, defaults: defaults,
		bBefore: harness.SnapshotTenant(t, f.w.B.Tenant.TenantID), projectJSON: projectJSON(t, p.ID),
	}
	l.create(t)
	l.nameConflict(t)
	l.rename(t)
	l.settings(t)
	l.keysAndData(t)
	l.deleteEnvironment(t)
	l.readBackDeleted(t)
	l.restore(t)
	l.deleteAgainAndPurge(t)
	l.sweep(t)
}

// projectJSON is the row of the project as JSON text: the whole row, to show that no step changed it.
func projectJSON(t *testing.T, id string) string {
	t.Helper()
	return harness.One[string](t, `select to_jsonb(p)::text from project p where id = $1`, id)
}

func (l *lifecycle) path(suffix string) string { return base(l.project.ID) + "/" + l.env.ID + suffix }

func (l *lifecycle) do(t *testing.T, cred harness.Credential, method, route string, body any) harness.Resp {
	return harness.API(t, l.s, cred, method, route, body)
}

// assertOthersUnchanged checks the sibling environments, their keys, the project and the other tenant.
func (l *lifecycle) assertOthersUnchanged(t *testing.T, withKeys bool) {
	t.Helper()
	var siblings []harness.EnvRow
	for _, e := range harness.EnvRowsOf(t, l.project.ID) {
		if e.ID != l.env.ID {
			siblings = append(siblings, e)
		}
	}
	harness.Equal(t, "sibling environments", siblings, l.defaults)
	if withKeys {
		harness.Equal(t, "keys of the sibling environments", l.keysOfDefaults(t), l.defaultKeys)
	}
	harness.Equal(t, "project row", projectJSON(t, l.project.ID), l.projectJSON)
	harness.AssertUnchanged(t, l.w.B.Tenant.TenantID, l.bBefore)
}

func (l *lifecycle) keysOfDefaults(t *testing.T) [][]harness.KeyRow {
	var out [][]harness.KeyRow
	for _, e := range l.defaults {
		out = append(out, harness.KeyRowsOf(t, l.project.ID, e.ID))
	}
	return out
}

func (l *lifecycle) assertRevokedAt(t *testing.T, id string, want *time.Time, what string) {
	t.Helper()
	harness.AssertSameNullableTime(t, what, harness.KeyRevokedAt(t, l.project.ID, l.env.ID, id), want)
}

func (l *lifecycle) settingsBody(t *testing.T, cred harness.Credential) harness.Resp {
	return l.do(t, cred, http.MethodGet, l.path("/settings"), nil)
}

func (l *lifecycle) assertRetention(t *testing.T, want any, what string) {
	t.Helper()
	r := l.settingsBody(t, l.owner).RequireStatus(t, http.StatusOK)
	r.ValidateContract(t)
	harness.Equal(t, what, r.Map(t), map[string]any{"ledgerRetentionDays": want})
}

func (l *lifecycle) patchRetention(t *testing.T, days any) map[string]any {
	r := l.do(t, l.owner, http.MethodPatch, l.path("/settings"), map[string]any{"ledgerRetentionDays": days}).RequireStatus(t, http.StatusOK)
	r.ValidateContract(t)
	return r.Map(t)
}

// create checks that a member may create an environment, and what it writes.
func (l *lifecycle) create(t *testing.T) {
	l.env = environment(t, l.createAsMember(t, "  Qa  "))
	e := l.env
	harness.Equal(t, "environment identity", [4]string{e.TenantID, e.ProjectID, e.Name, e.Slug}, [4]string{l.tenantA.TenantID, l.project.ID, "Qa", "qa"})
	harness.Equal(t, "environment retention", [2]any{e.DeletedAt, e.LedgerRetentionDays}, [2]any{(*string)(nil), (*int)(nil)})
	harness.Equal(t, "ignoredAttributes", e.IgnoredAttributes, map[string]any{})
	row := harness.EnvRowOf(t, e.ID)
	l.row = row
	harness.Equal(t, "row identity", [4]string{row.TenantID, row.ProjectID, row.Name, row.Slug}, [4]string{l.tenantA.TenantID, l.project.ID, "Qa", "qa"})
	harness.Equal(t, "row defaults", [3]any{row.DeletedAt, row.LedgerRetentionDays, row.IgnoredAttributes}, [3]any{(*time.Time)(nil), (*int)(nil), map[string]any{}})
	harness.AssertISO(t, "createdAt", e.CreatedAt, row.CreatedAt)
	l.assertOthersUnchanged(t, false)
	harness.Equal(t, "keys of a new environment", len(harness.KeyRowsOf(t, l.project.ID, e.ID)), 0)
	l.defaultKeys = l.keysOfDefaults(t)

	// read back: oldest first
	listed := l.list(t, l.owner, l.project.ID)
	var slugs []string
	for _, x := range listed {
		slugs = append(slugs, x.Slug)
	}
	harness.Equal(t, "environment slugs", slugs, []string{"dev", "staging", "prod", "qa"})
	last := harness.Find(t, listed, "the created environment", func(x harness.Environment) bool { return x.ID == e.ID })
	harness.Equal(t, "last listed environment", [5]string{last.ID, last.ProjectID, last.Name, last.Slug, last.CreatedAt}, [5]string{e.ID, l.project.ID, "Qa", "qa", e.CreatedAt})
	l.assertRetention(t, nil, "settings of a new environment")
}

// createAsMember creates an environment of the project as a member.
func (l *lifecycle) createAsMember(t *testing.T, name string) harness.Resp {
	return l.suite.create(t, l.w.A.As(harness.RoleMember), l.project.ID, name)
}

func (l *lifecycle) nameConflict(t *testing.T) {
	before := harness.EnvRowsOf(t, l.project.ID)
	harness.AssertCode(t, l.suite.create(t, l.owner, l.project.ID, "QA"), http.StatusConflict, "CONFLICT")
	harness.AssertCode(t, l.suite.create(t, l.owner, l.project.ID, "Qa"), http.StatusConflict, "CONFLICT")
	harness.Equal(t, "environments after name conflicts", harness.EnvRowsOf(t, l.project.ID), before)
}

// rename checks that an admin renames and the slug stays.
func (l *lifecycle) rename(t *testing.T) {
	r := l.do(t, l.w.A.As(harness.RoleAdmin), http.MethodPatch, l.path(""), map[string]any{"name": " Quality "})
	renamed := environment(t, r)
	want := l.env
	want.Name = "Quality"
	harness.Equal(t, "renamed environment", renamed, want)
	wantRow := l.row
	wantRow.Name = "Quality"
	row := harness.EnvRowOf(t, l.env.ID)
	harness.Equal(t, "renamed row", row, wantRow)
	listedEnv := harness.Find(t, l.list(t, l.owner, l.project.ID), "the renamed environment", func(e harness.Environment) bool { return e.ID == l.env.ID })
	harness.Equal(t, "listed environment", [2]string{listedEnv.Name, listedEnv.Slug}, [2]string{"Quality", "qa"})
	l.row = wantRow
	l.assertOthersUnchanged(t, false)
}

func (l *lifecycle) settings(t *testing.T) {
	harness.Equal(t, "settings", l.patchRetention(t, 30), map[string]any{"ledgerRetentionDays": float64(30)})
	row := harness.EnvRowOf(t, l.env.ID)
	harness.Equal(t, "row ledger_retention_days", row.LedgerRetentionDays, new(30))
	l.assertRetention(t, float64(30), "settings read back")
	harness.Equal(t, "settings reset", l.patchRetention(t, nil), map[string]any{"ledgerRetentionDays": nil})
	row = harness.EnvRowOf(t, l.env.ID)
	harness.Equal(t, "row after the reset", row, l.row)
}

// keysAndData mints a key and one revoked by hand, ingests with the key and reads the impact.
func (l *lifecycle) keysAndData(t *testing.T) {
	l.key = harness.MintAPIKey(t, l.s, l.owner, l.project.ID, l.env.ID, "qa-key")
	l.hand = harness.MintAPIKey(t, l.s, l.owner, l.project.ID, l.env.ID, "qa-hand")
	l.do(t, l.owner, http.MethodPost, l.path("/api-keys/"+l.hand.ID+"/revoke"), map[string]any{}).RequireStatus(t, http.StatusOK)
	l.handRevokedAt = harness.Deref(t, harness.KeyRevokedAt(t, l.project.ID, l.env.ID, l.hand.ID), "revoked_at of the key revoked by hand")
	harness.Equal(t, "ingest with the key", l.ingest(t, l.key.Secret), http.StatusOK)
	impact := l.impact(t, "/delete-impact")
	if impact.Projects != nil || impact.Environments != nil || impact.ActiveAPIKeys != 1 || impact.Spans <= 0 || impact.LastIngestAt == nil {
		t.Errorf("delete impact = %+v, want one active key, spans and a last ingest", impact)
	}
	l.defaultKeys = l.keysOfDefaults(t)
}

func (l *lifecycle) impact(t *testing.T, suffix string) harness.DeleteImpact {
	return harness.GetImpact(t, l.s, l.owner, l.path(suffix))
}

func (l *lifecycle) pendingOf(t *testing.T) []harness.PendingDeletion {
	return l.pending(t, l.project.ID)
}

func (l *lifecycle) deleteEnvironment(t *testing.T) {
	r := l.do(t, l.owner, http.MethodDelete, l.path(""), nil).RequireStatus(t, http.StatusOK)
	r.ValidateContract(t)
	result := harness.Decode[harness.DeleteResult](t, r)
	harness.Equal(t, "graceDays", result.GraceDays, harness.GraceDays)
	l.deletedAt = harness.Deref(t, harness.EnvRowOf(t, l.env.ID).DeletedAt, "deleted_at of the environment")
	harness.Equal(t, "purgeAfter", harness.ParseTime(t, result.PurgeAfter).UnixMilli(), l.deletedAt.UnixMilli()+harness.GraceMillis)
	l.assertRevokedAt(t, l.key.ID, &l.deletedAt, "key")
	l.assertRevokedAt(t, l.hand.ID, &l.handRevokedAt, "key revoked by hand")
	requested := harness.PurgeAudit(t, l.project.ID, l.env.ID, "requested")
	harness.Equal(t, "requested audit rows", len(requested), 1)
	l.assertAuditRow(t, harness.First(t, requested, "requested audit rows"), l.w.A.UserIDs[harness.RoleOwner])
	harness.AssertSameNullableTime(t, "audit requested_at", harness.First(t, requested, "requested audit rows").RequestedAt, &l.deletedAt)
	l.assertOthersUnchanged(t, true)
}

// assertAuditRow checks the scope, the project, the environment and the requester of an audit row.
func (l *lifecycle) assertAuditRow(t *testing.T, r harness.AuditRow, requestedBy string) {
	t.Helper()
	harness.Equal(t, "audit row", [4]string{r.Scope, harness.Deref(t, r.ProjectID, "audit project_id"), harness.Deref(t, r.EnvironmentID, "audit environment_id"), harness.Deref(t, r.RequestedBy, "audit requested_by")}, [4]string{"environment", l.project.ID, l.env.ID, requestedBy})
}

// readBackDeleted checks what the API says about an environment that waits for its purge.
func (l *lifecycle) readBackDeleted(t *testing.T) {
	harness.Equal(t, "listed environments", l.listedIDs(t, l.project.ID), l.defaultIDs())
	for _, c := range []struct {
		method, suffix string
		body           any
	}{{http.MethodGet, "/settings", nil}, {http.MethodGet, "/delete-impact", nil}, {http.MethodDelete, "", nil}, {http.MethodPatch, "", map[string]any{"name": "Zed"}}} {
		harness.AssertCode(t, l.do(t, l.owner, c.method, l.path(c.suffix), c.body), http.StatusNotFound, "NOT_FOUND")
	}
	harness.Equal(t, "requested audit rows", len(harness.PurgeAudit(t, l.project.ID, l.env.ID, "requested")), 1)
	pending := harness.First(t, l.pendingOf(t), "pending environments")
	harness.Equal(t, "pending environment", [3]any{pending.ID, pending.Name, pending.Purging}, [3]any{l.env.ID, "Quality", false})
	harness.AssertISO(t, "pending deletedAt", pending.DeletedAt, l.deletedAt)
	harness.AssertISO(t, "pending purgeAfter", pending.PurgeAfter, l.deletedAt.Add(harness.GraceMillis*time.Millisecond))
	harness.Equal(t, "pending environments", len(l.pendingOf(t)), 1)
	impact := l.impact(t, "/pending-impact")
	if impact.Environments != nil || impact.ActiveAPIKeys != 1 {
		t.Errorf("pending impact = %+v, want one key", impact)
	}
	harness.Equal(t, "ingest with the revoked key", l.ingest(t, l.key.Secret), http.StatusUnauthorized)
	// the slug of a pending environment is still taken
	harness.AssertCode(t, l.suite.create(t, l.owner, l.project.ID, "Qa"), http.StatusConflict, "CONFLICT")
}

func (l *lifecycle) defaultIDs() []string {
	var ids []string
	for _, e := range l.defaults {
		ids = append(ids, e.ID)
	}
	return ids
}

// restore checks that only the keys this delete revoked come back.
func (l *lifecycle) restore(t *testing.T) {
	r := l.do(t, l.owner, http.MethodPost, l.path("/restore"), map[string]any{}).RequireStatus(t, http.StatusOK)
	r.ValidateContract(t)
	harness.Equal(t, "restore result", r.Map(t), map[string]any{"restored": true})
	row := harness.EnvRowOf(t, l.env.ID)
	harness.Equal(t, "environment row after the restore", row, l.row)
	l.assertRevokedAt(t, l.key.ID, nil, "key")
	l.assertRevokedAt(t, l.hand.ID, &l.handRevokedAt, "key revoked by hand")
	cancelled := harness.PurgeAudit(t, l.project.ID, l.env.ID, "cancelled")
	harness.Equal(t, "cancelled audit rows", len(cancelled), 1)
	l.assertAuditRow(t, harness.First(t, cancelled, "cancelled audit rows"), l.w.A.UserIDs[harness.RoleOwner])
	harness.Equal(t, "requested audit rows", len(harness.PurgeAudit(t, l.project.ID, l.env.ID, "requested")), 1)
	l.assertOthersUnchanged(t, false)
	// read back
	harness.Equal(t, "listed environments", l.listedIDs(t, l.project.ID), append(l.defaultIDs(), l.env.ID))
	l.settingsBody(t, l.owner).RequireStatus(t, http.StatusOK)
	harness.Equal(t, "pending environments", len(l.pendingOf(t)), 0)
	harness.Equal(t, "ingest with the restored key", l.ingest(t, l.key.Secret), http.StatusOK)
	harness.Equal(t, "ingest with the key revoked by hand", l.ingest(t, l.hand.Secret), http.StatusUnauthorized)
	harness.AssertCode(t, l.do(t, l.owner, http.MethodPost, l.path("/restore"), map[string]any{}), http.StatusNotFound, "NOT_FOUND")
	harness.Equal(t, "cancelled audit rows after a second restore", len(harness.PurgeAudit(t, l.project.ID, l.env.ID, "cancelled")), 1)
}

func (l *lifecycle) deleteAgainAndPurge(t *testing.T) {
	l.do(t, l.owner, http.MethodDelete, l.path(""), nil).RequireStatus(t, http.StatusOK)
	r := l.do(t, l.owner, http.MethodPost, l.path("/purge"), map[string]any{}).RequireStatus(t, http.StatusOK)
	r.ValidateContract(t)
	harness.Equal(t, "purge result", r.Map(t), map[string]any{"purging": true})
	expedited := harness.PurgeAudit(t, l.project.ID, l.env.ID, "expedited")
	harness.Equal(t, "expedited audit rows", len(expedited), 1)
	l.assertAuditRow(t, harness.First(t, expedited, "expedited audit rows"), l.w.A.UserIDs[harness.RoleOwner])

	// The purge runs in the background and may finish before these reads. While the environment exists the restore is
	// refused (409) and the list says `purging`; once the sweep removed it the restore is a 404 or a 409.
	lateRestore := l.do(t, l.owner, http.MethodPost, l.path("/restore"), map[string]any{})
	latePending := l.pendingOf(t)
	if _, exists := harness.FindEnvRow(t, l.env.ID); exists {
		harness.AssertCode(t, lateRestore, http.StatusConflict, "CONFLICT")
		if len(latePending) != 1 || latePending[0].ID != l.env.ID || !latePending[0].Purging {
			t.Errorf("pending environments = %+v, want only %s, purging", latePending, l.env.ID)
		}
	} else if lateRestore.Status != http.StatusNotFound && lateRestore.Status != http.StatusConflict {
		t.Errorf("late restore -> %d, want 404 or 409", lateRestore.Status)
	}
	l.assertOthersUnchanged(t, false)
}

func (l *lifecycle) sweep(t *testing.T) {
	harness.RunTaskUntil(t, l.s, harness.TaskPurgeSweep, func() bool {
		_, exists := harness.FindEnvRow(t, l.env.ID)
		return !exists
	}, 0)
	harness.Equal(t, "keys after the purge", len(harness.KeyRowsOf(t, l.project.ID, l.env.ID)), 0)
	purged := harness.PurgeAudit(t, l.project.ID, l.env.ID, "purged")
	harness.First(t, purged, "purged audit rows")
	if !purged[len(purged)-1].Complete {
		t.Fatalf("the purge audit is not complete: %+v", purged)
	}
	events := 0
	for _, r := range purged {
		l.assertAuditRow(t, r, l.w.A.UserIDs[harness.RoleOwner])
		events += r.RowCounts["evidence_event"]
	}
	if events == 0 {
		t.Error("the purge removed no evidence_event rows")
	}
	harness.Equal(t, "requested audit rows", len(harness.PurgeAudit(t, l.project.ID, l.env.ID, "requested")), 2)
	harness.Equal(t, "cancelled audit rows", len(harness.PurgeAudit(t, l.project.ID, l.env.ID, "cancelled")), 1)
	harness.Equal(t, "expedited audit rows", len(harness.PurgeAudit(t, l.project.ID, l.env.ID, "expedited")), 1)
	for _, c := range []struct {
		method, suffix string
		body           any
	}{{http.MethodGet, "/settings", nil}, {http.MethodGet, "/pending-impact", nil}, {http.MethodPost, "/purge", map[string]any{}}, {http.MethodPost, "/restore", map[string]any{}}} {
		harness.AssertCode(t, l.do(t, l.owner, c.method, l.path(c.suffix), c.body), http.StatusNotFound, "NOT_FOUND")
	}
	harness.Equal(t, "pending environments", len(l.pendingOf(t)), 0)
	harness.Equal(t, "environments after the purge", harness.EnvRowsOf(t, l.project.ID), l.defaults)
	harness.AssertUnchanged(t, l.w.B.Tenant.TenantID, l.bBefore)
}
