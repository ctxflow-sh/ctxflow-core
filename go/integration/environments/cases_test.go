//go:build integration

package environments

import (
	"net/http"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

func (f *suite) parentDeleted(t *testing.T) {
	p, envs := f.newProject(t, "Env Parent Deleted")
	dev, sibling := envs[0], envs[1]
	f.call(t, f.owner(), http.MethodDelete, base(p.ID)+"/"+dev.ID, nil).RequireStatus(t, http.StatusOK)
	f.call(t, f.owner(), http.MethodDelete, path(p.ID), nil).RequireStatus(t, http.StatusOK)
	harness.WaitPurgeIdle(t, f.s)
	tenant := f.w.A.Tenant.TenantID
	before := harness.SnapshotTenant(t, tenant)
	audit := harness.One[int](t, `select count(*)::int from purge_audit where tenant_id = $1`, tenant)
	for _, action := range []string{"restore", "purge"} {
		harness.AssertErrorCode(t, f.call(t, f.owner(), http.MethodPost, base(p.ID)+"/"+dev.ID+"/"+action, map[string]any{}), http.StatusConflict, "CONFLICT")
	}
	harness.AssertUnchanged(t, tenant, before)
	harness.AssertEqual(t, harness.One[int](t, `select count(*)::int from purge_audit where tenant_id = $1`, tenant), audit, "purge_audit rows")
	// a live environment of a deleted project: delete is 404
	harness.AssertErrorCode(t, f.call(t, f.owner(), http.MethodDelete, base(p.ID)+"/"+sibling.ID, nil), http.StatusNotFound, "NOT_FOUND")
}

// path is the route of a project.
func path(projectID string) string { return harness.ProjectsPath + "/" + projectID }

func (f *suite) graceOver(t *testing.T) {
	p, envs := f.newProject(t, "Env Late")
	dev := envs[0]
	route := base(p.ID) + "/" + dev.ID
	f.call(t, f.owner(), http.MethodDelete, route, nil).RequireStatus(t, http.StatusOK)
	// the test sets the time; the 7 days are in the database
	harness.Exec(t, `update environment set deleted_at = now() - interval '8 days' where id = $1`, dev.ID)
	tenant := f.w.A.Tenant.TenantID
	before := harness.SnapshotTenant(t, tenant)
	harness.AssertErrorCode(t, f.call(t, f.owner(), http.MethodPost, route+"/restore", map[string]any{}), http.StatusConflict, "CONFLICT")
	harness.AssertUnchanged(t, tenant, before)
	harness.AssertEqual(t, len(harness.PurgeAudit(t, p.ID, dev.ID, "cancelled")), 0, "cancelled audit rows")
}

func (f *suite) planLimit(t *testing.T) {
	owner := f.lw.A.As(harness.RoleOwner)
	tenant := f.lw.A.Tenant
	route := base(tenant.ProjectID) + "/" + tenant.EnvironmentID + "/settings"
	call := func(method, route string, body any) harness.Resp {
		return harness.API(t, f.limited, owner, method, route, body)
	}
	limit := map[string]any{"code": "limit_reached", "limit": "retention.max_days", "max": float64(30)}
	before, _ := harness.FindEnvRow(t, tenant.EnvironmentID)
	for _, days := range []any{31, nil} {
		over := harness.AssertErrorCode(t, call(http.MethodPatch, route, map[string]any{"ledgerRetentionDays": days}), http.StatusConflict, "LIMIT_EXCEEDED")
		harness.AssertEqual(t, over.Data, limit, "limit data")
	}
	after, _ := harness.FindEnvRow(t, tenant.EnvironmentID)
	harness.AssertEqual(t, after, before, "environment row after the refusals")
	ok := call(http.MethodPatch, route, map[string]any{"ledgerRetentionDays": 30}).RequireStatus(t, http.StatusOK)
	harness.AssertEqual(t, ok.Map(t), map[string]any{"ledgerRetentionDays": float64(30)}, "settings")
	after, _ = harness.FindEnvRow(t, tenant.EnvironmentID)
	harness.AssertEqual(t, after.LedgerRetentionDays, ptr(30), "row ledger_retention_days")
	// a new environment takes the limit as its retention
	created := environment(t, call(http.MethodPost, base(tenant.ProjectID), map[string]any{"name": "Capped"}))
	harness.AssertEqual(t, created.LedgerRetentionDays, ptr(30), "ledgerRetentionDays of a new environment")
	row, _ := harness.FindEnvRow(t, created.ID)
	harness.AssertEqual(t, row.LedgerRetentionDays, ptr(30), "row ledger_retention_days of a new environment")
	// the limit is checked after the existence of the environment
	harness.AssertErrorCode(t, call(http.MethodPatch, base(tenant.ProjectID)+"/env-missing/settings", map[string]any{"ledgerRetentionDays": 31}), http.StatusNotFound, "NOT_FOUND")
}
