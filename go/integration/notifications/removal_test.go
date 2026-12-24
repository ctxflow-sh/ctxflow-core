//go:build integration

package notifications

import (
	"net/http"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// removal is one organization with events of every scope, each read by its two users, next to organization B with one of
// its own. The deletes go through the API; the events are seeded (see stored_test.go).
type removal struct {
	*suite
	tenant        harness.Tenant
	owner, leaver person
	bBefore       harness.TenantSnapshot
}

// newRemoval seeds the organization with its two users and the event of organization B.
func newRemoval(t *testing.T, label string) *removal {
	t.Helper()
	f := newSuite(t)
	tenant := harness.SeedTenant(t, label)
	r := &removal{suite: f, tenant: tenant, owner: member(t, tenant, harness.RoleOwner), leaver: member(t, tenant, harness.RoleMember)}
	r.seed(t, label+"-b", scopeOf{tenant: f.w.B.Tenant.TenantID}, f.w.B.UserIDs[harness.RoleOwner])
	return r
}

// seed stores the event name in scope with the state of every user given.
func (r *removal) seed(t *testing.T, name string, scope scopeOf, users ...string) {
	t.Helper()
	insertEvent(t, name, scope, 1, live)
	for _, user := range users {
		eventState(t, user, name)
	}
}

// both seeds an event read by the two users of the organization.
func (r *removal) both(t *testing.T, id string, scope scopeOf) {
	t.Helper()
	r.seed(t, id, scope, r.owner.id, r.leaver.id)
}

// snapshotB records organization B before the delete.
func (r *removal) snapshotB(t *testing.T) {
	t.Helper()
	r.bBefore = harness.SnapshotTenant(t, r.w.B.Tenant.TenantID)
}

// assertLeft checks that, of the events whose name starts with label, only kept and the one of B are left, each with the
// states of its readers and no other.
func (r *removal) assertLeft(t *testing.T, label string, kept ...string) {
	t.Helper()
	bEvent := label + "-b"
	states := []string{r.w.B.UserIDs[harness.RoleOwner] + " " + bEvent}
	for _, id := range kept {
		states = append(states, r.owner.id+" "+id, r.leaver.id+" "+id)
	}
	harness.Equal(t, "events", eventsWhere(t, `starts_with(title, $1)`, label+"-"), sorted(append(kept, bEvent)))
	harness.Equal(t, "states of events", statesOfEvents(t, `starts_with(n.title, $1)`, label+"-"), sorted(states))
	harness.AssertUnchanged(t, r.w.B.Tenant.TenantID, r.bBefore)
}

// call sends a request as the owner of the organization and requires 200.
func (r *removal) call(t *testing.T, method, path string, body any) {
	t.Helper()
	harness.API(t, r.s, r.owner.cred, method, path, body).RequireStatus(t, http.StatusOK)
}

// Purging an environment leaves no notification or per-user state of it.
func TestEnvironmentPurgeRemovesItsNotifications(t *testing.T) {
	r := newRemoval(t, "rm-env")
	tenant, doomed := r.tenant, harness.SeedEnvironment(t, r.tenant, "doomed")
	r.both(t, "rm-env-org", scopeOf{tenant: tenant.TenantID})
	r.both(t, "rm-env-project", scopeOf{tenant: tenant.TenantID, project: tenant.ProjectID})
	r.both(t, "rm-env-sibling", scopeOf{tenant: tenant.TenantID, project: tenant.ProjectID, environment: tenant.EnvironmentID})
	gone := scopeOf{tenant: tenant.TenantID, project: tenant.ProjectID, environment: doomed.EnvironmentID}
	r.both(t, "rm-env-gone", gone)
	gone.user = r.leaver.id
	r.seed(t, "rm-env-gone-addressed", gone, r.leaver.id)
	r.snapshotB(t)

	path := harness.ProjectsPath + "/" + tenant.ProjectID + "/environments/" + doomed.EnvironmentID
	r.call(t, http.MethodDelete, path, nil)
	r.call(t, http.MethodPost, path+"/purge", map[string]any{})
	harness.RunTaskUntil(t, r.s, harness.TaskPurgeSweep, func() bool {
		_, exists := harness.FindEnvRow(t, doomed.EnvironmentID)
		return !exists
	}, 0)

	r.assertLeft(t, "rm-env", "rm-env-org", "rm-env-project", "rm-env-sibling")
}

// Purging a project leaves no notification or per-user state of it or of its environments.
func TestProjectPurgeRemovesItsNotifications(t *testing.T) {
	r := newRemoval(t, "rm-project")
	tenant := r.tenant
	project := harness.CreateProject(t, r.s, r.owner.cred, "Doomed")
	environment := harness.First(t, harness.EnvRowsOf(t, project.ID), "environments of the project")
	r.both(t, "rm-project-org", scopeOf{tenant: tenant.TenantID})
	r.both(t, "rm-project-sibling", scopeOf{tenant: tenant.TenantID, project: tenant.ProjectID})
	r.both(t, "rm-project-sibling-env", scopeOf{tenant: tenant.TenantID, project: tenant.ProjectID, environment: tenant.EnvironmentID})
	r.both(t, "rm-project-gone", scopeOf{tenant: tenant.TenantID, project: project.ID})
	r.both(t, "rm-project-gone-env", scopeOf{tenant: tenant.TenantID, project: project.ID, environment: environment.ID})
	r.snapshotB(t)

	path := harness.ProjectsPath + "/" + project.ID
	r.call(t, http.MethodDelete, path, nil)
	r.call(t, http.MethodPost, path+"/purge", map[string]any{})
	harness.RunTaskUntil(t, r.s, harness.TaskPurgeSweep, func() bool {
		_, exists := harness.FindProjectRow(t, project.ID)
		return !exists
	}, 0)

	r.assertLeft(t, "rm-project", "rm-project-org", "rm-project-sibling", "rm-project-sibling-env")
}

// Purging an organization leaves no notification or per-user state of it; the personal ones of its members stay.
func TestOrganizationPurgeRemovesItsNotifications(t *testing.T) {
	r := newRemoval(t, "rm-org")
	tenant := r.tenant
	r.both(t, "rm-org-org", scopeOf{tenant: tenant.TenantID})
	r.both(t, "rm-org-env", scopeOf{tenant: tenant.TenantID, project: tenant.ProjectID, environment: tenant.EnvironmentID})
	r.both(t, "rm-org-addressed", scopeOf{tenant: tenant.TenantID, user: r.owner.id})
	r.seed(t, "rm-org-personal", scopeOf{user: r.owner.id}, r.owner.id)
	// The state of a condition of the organization, written by the API.
	r.fill(t, r.owner, warnAt)
	warning := harness.Find(t, r.list(t, r.owner, "?severity=info"), "quota warning",
		func(n notification) bool { return n.Kind == kindWarn })
	r.patch(t, r.owner, warning.Ref, map[string]any{"read": true})
	conditions := func() int {
		return count(t, "notification_receipt", `condition_key is not null and (tenant_id = $1 or strpos(condition_key, $1) > 0)`, tenant.TenantID)
	}
	harness.Equal(t, "condition states before", conditions(), 1)
	r.snapshotB(t)

	r.call(t, http.MethodDelete, "/api/v1/organization", nil)
	// Past the grace period: the days are in the database.
	harness.Exec(t, `update organization_deletion set requested_at = now() - interval '8 days' where tenant_id = $1`, tenant.TenantID)
	harness.Exec(t, `update environment set deleted_at = now() - interval '8 days' where tenant_id = $1`, tenant.TenantID)
	harness.Exec(t, `update project set deleted_at = now() - interval '8 days' where tenant_id = $1`, tenant.TenantID)
	harness.RunTaskUntil(t, r.s, harness.TaskPurgeSweep, func() bool {
		return count(t, "organization", `id = $1`, tenant.TenantID) == 0
	}, 0)

	harness.Equal(t, "events of the organization", count(t, "notification", `tenant_id = $1`, tenant.TenantID), 0)
	harness.Equal(t, "states of the organization", count(t, "notification_receipt", `tenant_id = $1`, tenant.TenantID), 0)
	harness.Equal(t, "condition states", conditions(), 0)
	harness.Equal(t, "events left", eventsWhere(t, `starts_with(title, 'rm-org-')`), []string{"rm-org-b", "rm-org-personal"})
	harness.Equal(t, "states of events left", statesOfEvents(t, `starts_with(n.title, 'rm-org-')`),
		sorted([]string{r.w.B.UserIDs[harness.RoleOwner] + " rm-org-b", r.owner.id + " rm-org-personal"}))
	harness.AssertUnchanged(t, r.w.B.Tenant.TenantID, r.bBefore)
}

// Deleting an account removes its personal notifications and its per-user state; those of others stay.
func TestAccountDeletionRemovesItsNotifications(t *testing.T) {
	r := newRemoval(t, "rm-account")
	tenant := r.tenant
	r.both(t, "rm-account-org", scopeOf{tenant: tenant.TenantID})
	r.both(t, "rm-account-env", scopeOf{tenant: tenant.TenantID, project: tenant.ProjectID, environment: tenant.EnvironmentID})
	r.seed(t, "rm-account-personal", scopeOf{user: r.leaver.id}, r.leaver.id)
	r.seed(t, "rm-account-addressed", scopeOf{tenant: tenant.TenantID, user: r.leaver.id}, r.leaver.id)
	r.seed(t, "rm-account-owners", scopeOf{user: r.owner.id}, r.owner.id)
	// Condition states: the quota warning of each user through the API, and a personal condition of the one who leaves.
	r.fill(t, r.owner, warnAt)
	for _, p := range []person{r.owner, r.leaver} {
		warning := harness.Find(t, r.list(t, p, "?severity=info"), "quota warning",
			func(n notification) bool { return n.Kind == kindWarn })
		r.patch(t, p, warning.Ref, map[string]any{"read": true})
	}
	conditionState(t, r.leaver.id, "", "email.unverified:"+r.leaver.id, 0)
	r.snapshotB(t)

	link := harness.RequestAccountDeleteLink(t, r.s, r.leaver.cred, r.leaver.id)
	harness.Get(t, r.s, r.leaver.cred, "/api/auth/delete-user/callback?token="+link.DeleteAccountToken()).RequireStatus(t, http.StatusOK)
	harness.Equal(t, "the user", harness.UserExists(t, r.leaver.id), false)

	harness.Equal(t, "events of the deleted user", count(t, "notification", `user_id = $1`, r.leaver.id), 0)
	harness.Equal(t, "states of the deleted user", count(t, "notification_receipt", `user_id = $1`, r.leaver.id), 0)
	harness.Equal(t, "events left", eventsWhere(t, `starts_with(title, 'rm-account-')`),
		[]string{"rm-account-b", "rm-account-env", "rm-account-org", "rm-account-owners"})
	harness.Equal(t, "states of events left", statesOfEvents(t, `starts_with(n.title, 'rm-account-')`),
		sorted([]string{
			r.w.B.UserIDs[harness.RoleOwner] + " rm-account-b", r.owner.id + " rm-account-env",
			r.owner.id + " rm-account-org", r.owner.id + " rm-account-owners",
		}))
	harness.Equal(t, "condition states of the owner", count(t, "notification_receipt", `user_id = $1 and condition_key is not null`, r.owner.id), 1)
	harness.AssertUnchanged(t, r.w.B.Tenant.TenantID, r.bBefore)
}
