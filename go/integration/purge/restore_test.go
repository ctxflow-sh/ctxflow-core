//go:build integration

package purge

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

const (
	// orgPath is the organization routes of the management API.
	orgPath              = "/api/v1/organization"
	deletedOrganizations = orgPath + "/deleted"
	deletedProjects      = orgPath + "/deleted-projects"
	// grace is the grace period of a deletion as a duration.
	grace = time.Duration(harness.GraceMillis) * time.Millisecond
)

// TestRestore checks the cancel of a deletion: the restore of an environment, a project and an organization.
func TestRestore(t *testing.T) {
	f := &suite{s: harness.StartServer(t)}
	t.Run("restores an environment with the keys its delete revoked, and nothing else", f.restoreEnvironment)
	t.Run("does not restore an environment whose project is deleted (409)", f.restoreUnderDeletedProject)
	t.Run("restores a project with the environments deleted with it, not the one deleted before", f.restoreProject)
	t.Run("restores an organization for its owner only, and the owner can switch back to it", f.restoreOrganization)
	t.Run("is not blocked by an older, unrelated purge, and refuses past the grace period", f.restoreAfterOlderPurge)
}

// restore posts a restore route as cookie and returns the status.
func (f *suite) restore(t *testing.T, cookie, path string) int {
	t.Helper()
	return f.call(t, cookie, http.MethodPost, path, map[string]any{}).Status
}

// assertRestored requires 200 and the body {"restored": true}.
func assertRestored(t *testing.T, res harness.Resp) {
	t.Helper()
	if body := harness.OKExact[struct{ Restored bool }](t, res); !body.Restored {
		t.Errorf("restored is false: %s", res.Body)
	}
}

// mustRestore posts a restore route as cookie and requires it to restore.
func (f *suite) mustRestore(t *testing.T, cookie, path string) {
	t.Helper()
	assertRestored(t, f.call(t, cookie, http.MethodPost, path, map[string]any{}))
}

func (f *suite) mustDelete(t *testing.T, cookie, path string) {
	t.Helper()
	f.call(t, cookie, http.MethodDelete, path, nil).RequireStatus(t, http.StatusOK)
}

func (f *suite) restoreEnvironment(t *testing.T) {
	tenant := harness.SeedTenant(t, "restore-env")
	owner := harness.SeedSession(t, tenant)
	member := harness.SeedMember(t, tenant, harness.MemberOpts{Role: harness.RoleMember}).Cookie
	handKey := harness.SeedIngestKey(t, tenant, true)
	base := harness.ProjectsPath + "/" + tenant.ProjectID + "/environments"
	envPath := base + "/" + tenant.EnvironmentID
	deleted := harness.ProjectsPath + "/" + tenant.ProjectID + "/deleted-environments"

	// Not pending: 404.
	harness.Equal(t, "restore of an environment that is not pending", f.restore(t, owner, envPath+"/restore"), http.StatusNotFound)
	f.mustDelete(t, owner, envPath)
	harness.Equal(t, "ingest after the delete", harness.PostEmptyExport(t, f.s, tenant.Secret), http.StatusUnauthorized)
	harness.Equal(t, "status after the delete", f.envStatus(t, owner, tenant.EnvironmentID), http.StatusNotFound)

	// The owner lists it with its purge time; a member cannot list or restore.
	pending := harness.ListPending(t, f.s, harness.Credential{Cookie: owner}, tenant.ProjectID)
	item := harness.Only(t, pending, "pending environments")
	harness.Equal(t, "pending id", item.ID, tenant.EnvironmentID)
	if gap := harness.ParseTime(t, item.PurgeAfter).Sub(harness.ParseTime(t, item.DeletedAt)); gap != grace {
		t.Errorf("purgeAfter is %v after deletedAt, want %v", gap, grace)
	}
	harness.Equal(t, "list as a member", f.call(t, member, http.MethodGet, deleted, nil).Status, http.StatusForbidden)
	harness.Equal(t, "restore as a member", f.restore(t, member, envPath+"/restore"), http.StatusForbidden)

	f.mustRestore(t, owner, envPath+"/restore")
	harness.Equal(t, "ingest after the restore", harness.PostEmptyExport(t, f.s, tenant.Secret), http.StatusOK)
	harness.Equal(t, "ingest with the key revoked by hand", harness.PostEmptyExport(t, f.s, handKey), http.StatusUnauthorized)
	harness.Equal(t, "status after the restore", f.envStatus(t, owner, tenant.EnvironmentID), http.StatusOK)
	harness.Equal(t, "pending environments", len(harness.ListPending(t, f.s, harness.Credential{Cookie: owner}, tenant.ProjectID)), 0)
	f.assertCancelled(t, tenant, "environment", &tenant.EnvironmentID)
	// The requested row of the delete stays next to the cancelled one.
	harness.Equal(t, "requested rows", harness.Count(t, `select count(*)::int from purge_audit
		where tenant_id = $1 and event = 'requested' and environment_id = $2`, tenant.TenantID, tenant.EnvironmentID), 1)
	// Restoring twice: it is no longer pending.
	harness.Equal(t, "second restore", f.restore(t, owner, envPath+"/restore"), http.StatusNotFound)

	// Once the purge has started (a purged row), 409 and the environment stays deleted.
	f.mustDelete(t, owner, envPath)
	markPurgeStarted(t, "environment", tenant, tenant.EnvironmentID)
	harness.Equal(t, "restore after the purge started", f.restore(t, owner, envPath+"/restore"), http.StatusConflict)
	harness.Deref(t, harness.EnvRowOf(t, tenant.EnvironmentID).DeletedAt, "deleted_at")
	harness.Equal(t, "cancelled rows", len(harness.TenantPurgeAudit(t, tenant.TenantID, "cancelled")), 1)
}

// assertCancelled checks that the tenant has one cancelled audit row, of the scope, the project and the environment (nil
// for none), asked by a user.
func (f *suite) assertCancelled(t *testing.T, tenant harness.Tenant, scope string, environmentID *string) {
	t.Helper()
	row := harness.Only(t, harness.TenantPurgeAudit(t, tenant.TenantID, "cancelled"), "cancelled audit rows")
	harness.Equal(t, "audit row", [3]any{row.Scope, row.ProjectID, row.EnvironmentID}, [3]any{scope, &tenant.ProjectID, environmentID})
	if by := harness.Deref(t, row.RequestedBy, "requested_by"); !strings.HasPrefix(by, "usr-") {
		t.Errorf("requested_by %q is not a user id", by)
	}
	harness.Deref(t, row.RequestedAt, "requested_at")
}

func (f *suite) restoreUnderDeletedProject(t *testing.T) {
	tenant := harness.SeedTenant(t, "restore-env-parent")
	owner := harness.SeedSession(t, tenant)
	envPath := harness.ProjectsPath + "/" + tenant.ProjectID + "/environments/" + tenant.EnvironmentID
	f.call(t, owner, http.MethodDelete, envPath, nil)
	harness.Exec(t, `update project set deleted_at = now() where id = $1`, tenant.ProjectID)
	harness.Equal(t, "restore under a deleted project", f.restore(t, owner, envPath+"/restore"), http.StatusConflict)
}

func (f *suite) restoreProject(t *testing.T) {
	tenant := harness.SeedTenant(t, "restore-prj")
	early := harness.SeedEnvironment(t, tenant, "early")
	owner := harness.SeedSession(t, tenant)
	admin := harness.SeedMember(t, tenant, harness.MemberOpts{Role: harness.RoleAdmin}).Cookie
	viewer := harness.SeedMember(t, tenant, harness.MemberOpts{Role: harness.RoleViewer}).Cookie
	handKey := harness.SeedIngestKey(t, tenant, true)
	base := harness.ProjectsPath + "/" + tenant.ProjectID

	harness.Equal(t, "restore of a project that is not pending", f.restore(t, owner, base+"/restore"), http.StatusNotFound)
	// early is deleted on its own first, then the project.
	f.mustDelete(t, owner, base+"/environments/"+early.EnvironmentID)
	f.mustDelete(t, owner, base)
	harness.Equal(t, "ingest after the delete", harness.PostEmptyExport(t, f.s, tenant.Secret), http.StatusUnauthorized)
	harness.Equal(t, "the project after the delete", f.call(t, owner, http.MethodGet, base, nil).Status, http.StatusNotFound)

	harness.Equal(t, "deleted projects", f.ids(t, admin, deletedProjects), []string{tenant.ProjectID})
	harness.Equal(t, "list as a viewer", f.call(t, viewer, http.MethodGet, deletedProjects, nil).Status, http.StatusForbidden)
	harness.Equal(t, "restore as a viewer", f.restore(t, viewer, base+"/restore"), http.StatusForbidden)

	// Purge started on the environment deleted with the project: 409.
	markPurgeStarted(t, "environment", tenant, tenant.EnvironmentID)
	harness.Equal(t, "restore after the purge started", f.restore(t, admin, base+"/restore"), http.StatusConflict)
	harness.Exec(t, `delete from purge_audit where tenant_id = $1 and event = 'purged'`, tenant.TenantID)

	f.mustRestore(t, admin, base+"/restore")
	harness.Equal(t, "the project after the restore", f.call(t, owner, http.MethodGet, base, nil).Status, http.StatusOK)
	harness.Equal(t, "ingest after the restore", harness.PostEmptyExport(t, f.s, tenant.Secret), http.StatusOK)
	harness.Equal(t, "ingest with the key revoked by hand", harness.PostEmptyExport(t, f.s, handKey), http.StatusUnauthorized)
	// The environment deleted earlier stays deleted, with its key revoked.
	harness.Equal(t, "ingest into the environment deleted earlier", harness.PostEmptyExport(t, f.s, early.Secret), http.StatusUnauthorized)
	harness.Equal(t, "environments", f.ids(t, owner, base+"/environments"), []string{tenant.EnvironmentID})
	harness.Equal(t, "deleted environments", f.ids(t, owner, base+"/deleted-environments"), []string{early.EnvironmentID})
	cancelled := harness.TenantPurgeAudit(t, tenant.TenantID, "cancelled")
	harness.Equal(t, "cancelled scopes", harness.Pluck(cancelled, func(a harness.AuditRow) string { return a.Scope }), []string{"project"})
	harness.Equal(t, "cancelled project", cancelled[0].ProjectID, &tenant.ProjectID)
	harness.Equal(t, "second restore", f.restore(t, owner, base+"/restore"), http.StatusNotFound)
}

func (f *suite) restoreOrganization(t *testing.T) {
	tenant := harness.SeedTenant(t, "restore-org")
	owner := harness.SeedSession(t, tenant)
	admin := harness.SeedMember(t, tenant, harness.MemberOpts{Role: harness.RoleAdmin}).Cookie
	outsider := harness.SeedUser(t)
	handKey := harness.SeedIngestKey(t, tenant, true)
	restoreAs := func(cookie string) harness.Resp {
		t.Helper()
		return f.call(t, cookie, http.MethodPost, orgPath+"/restore", map[string]any{"organizationId": tenant.TenantID})
	}
	restore := func(cookie string) int { return restoreAs(cookie).Status }

	// Not deleted: 404 for the owner.
	harness.Equal(t, "restore of an organization that is not deleted", restore(owner), http.StatusNotFound)
	f.mustDelete(t, owner, orgPath)
	harness.Equal(t, "ingest after the delete", harness.PostEmptyExport(t, f.s, tenant.Secret), http.StatusUnauthorized)

	// Only the owner lists and restores it: an admin and a user outside get 403.
	listed := harness.OK[[]struct{ ID, RequestedAt, PurgeAfter string }](t, f.call(t, owner, http.MethodGet, deletedOrganizations, nil))
	harness.Equal(t, "deleted organizations", harness.Pluck(listed, func(o struct{ ID, RequestedAt, PurgeAfter string }) string { return o.ID }), []string{tenant.TenantID})
	harness.Equal(t, "deleted organizations of an admin", len(f.ids(t, admin, deletedOrganizations)), 0)
	harness.Equal(t, "restore as an admin", restore(admin), http.StatusForbidden)
	harness.Equal(t, "restore as a user outside", restore(outsider.Cookie), http.StatusForbidden)

	markPurgeStarted(t, "project", tenant, "")
	harness.Equal(t, "restore after the purge started", restore(owner), http.StatusConflict)
	harness.Exec(t, `delete from purge_audit where tenant_id = $1 and event = 'purged'`, tenant.TenantID)

	assertRestored(t, restoreAs(owner))
	harness.Equal(t, "deletion markers", harness.Count(t, `select count(*)::int from organization_deletion where tenant_id = $1`, tenant.TenantID), 0)
	harness.Equal(t, "ingest after the restore", harness.PostEmptyExport(t, f.s, tenant.Secret), http.StatusOK)
	harness.Equal(t, "ingest with the key revoked by hand", harness.PostEmptyExport(t, f.s, handKey), http.StatusUnauthorized)
	// The organization answers again: the owner switches back to it and reads its project.
	f.call(t, owner, http.MethodPost, "/api/v1/auth/organization/set-active", map[string]any{"organizationId": tenant.TenantID}).RequireStatus(t, http.StatusOK)
	harness.Equal(t, "the project", f.call(t, owner, http.MethodGet, harness.ProjectsPath+"/"+tenant.ProjectID, nil).Status, http.StatusOK)
	harness.Equal(t, "deleted organizations", len(f.ids(t, owner, deletedOrganizations)), 0)
	cancelled := harness.Only(t, harness.TenantPurgeAudit(t, tenant.TenantID, "cancelled"), "cancelled audit rows")
	harness.Equal(t, "audit row", [2]any{cancelled.Scope, cancelled.ProjectID}, [2]any{"organization", (*string)(nil)})
	harness.Equal(t, "second restore", restore(owner), http.StatusNotFound)
}

func (f *suite) restoreAfterOlderPurge(t *testing.T) {
	tenant := harness.SeedTenant(t, "restore-old-purge")
	old := harness.SeedEnvironment(t, tenant, "old")
	owner := harness.SeedSession(t, tenant)
	// A co-owner whose role is stored comma-separated.
	co := harness.SeedMember(t, tenant, harness.MemberOpts{Role: harness.RoleViewer}).Cookie
	harness.Exec(t, `update member set role = 'admin,owner' where organization_id = $1 and role = 'viewer'`, tenant.TenantID)
	base := harness.ProjectsPath + "/" + tenant.ProjectID
	// old was deleted on its own and its purge ran a day ago (a purged row before this delete).
	f.mustDelete(t, owner, base+"/environments/"+old.EnvironmentID)
	markPurgeStarted(t, "environment", tenant, old.EnvironmentID)
	harness.Exec(t, `update purge_audit set requested_at = now() - interval '2 days'
		where tenant_id = $1 and event = 'requested' and environment_id = $2`, tenant.TenantID, old.EnvironmentID)

	f.mustDelete(t, owner, base)
	harness.Equal(t, "deleted projects", f.ids(t, owner, deletedProjects), []string{tenant.ProjectID})
	f.mustRestore(t, owner, base+"/restore")

	// The same for the organization, restored by the co-owner (role "admin,owner").
	f.mustDelete(t, owner, orgPath)
	harness.Equal(t, "deleted organizations of the co-owner", f.ids(t, co, deletedOrganizations), []string{tenant.TenantID})
	assertRestored(t, f.call(t, co, http.MethodPost, orgPath+"/restore", map[string]any{"organizationId": tenant.TenantID}))

	// Past the grace period nothing is restored, even before the sweep has purged it.
	late := harness.SeedTenant(t, "restore-late")
	lateOwner := harness.SeedSession(t, late)
	lateEnv := harness.ProjectsPath + "/" + late.ProjectID + "/environments/" + late.EnvironmentID
	f.call(t, lateOwner, http.MethodDelete, lateEnv, nil)
	harness.Exec(t, `update environment set deleted_at = now() - interval '8 days' where id = $1`, late.EnvironmentID)
	harness.Equal(t, "restore past the grace period", f.restore(t, lateOwner, lateEnv+"/restore"), http.StatusConflict)
}
