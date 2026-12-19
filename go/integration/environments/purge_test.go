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
	harness.API(t, f.s, f.owner(), http.MethodDelete, base(p.ID)+"/"+dev.ID, nil).RequireStatus(t, http.StatusOK)
	harness.API(t, f.s, f.owner(), http.MethodDelete, path(p.ID), nil).RequireStatus(t, http.StatusOK)
	harness.WaitPurgeIdle(t, f.s)
	tenant := f.w.A.Tenant.TenantID
	before := harness.SnapshotTenant(t, tenant)
	audit := harness.One[int](t, `select count(*)::int from purge_audit where tenant_id = $1`, tenant)
	for _, action := range []string{"restore", "purge"} {
		harness.AssertCode(t, harness.API(t, f.s, f.owner(), http.MethodPost, base(p.ID)+"/"+dev.ID+"/"+action, map[string]any{}), http.StatusConflict, "CONFLICT")
	}
	harness.AssertUnchanged(t, tenant, before)
	harness.Equal(t, "purge_audit rows", harness.One[int](t, `select count(*)::int from purge_audit where tenant_id = $1`, tenant), audit)
	// a live environment of a deleted project: delete is 404
	harness.AssertCode(t, harness.API(t, f.s, f.owner(), http.MethodDelete, base(p.ID)+"/"+sibling.ID, nil), http.StatusNotFound, "NOT_FOUND")
}

// path is the route of a project.
func path(projectID string) string { return harness.ProjectsPath + "/" + projectID }

func (f *suite) graceOver(t *testing.T) {
	p, envs := f.newProject(t, "Env Late")
	dev := envs[0]
	route := base(p.ID) + "/" + dev.ID
	harness.API(t, f.s, f.owner(), http.MethodDelete, route, nil).RequireStatus(t, http.StatusOK)
	// the test sets the time; the 7 days are in the database
	harness.Exec(t, `update environment set deleted_at = now() - interval '8 days' where id = $1`, dev.ID)
	tenant := f.w.A.Tenant.TenantID
	before := harness.SnapshotTenant(t, tenant)
	harness.AssertCode(t, harness.API(t, f.s, f.owner(), http.MethodPost, route+"/restore", map[string]any{}), http.StatusConflict, "CONFLICT")
	harness.AssertUnchanged(t, tenant, before)
	harness.Equal(t, "cancelled audit rows", len(harness.PurgeAudit(t, p.ID, dev.ID, "cancelled")), 0)
}
