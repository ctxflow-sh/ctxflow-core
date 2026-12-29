//go:build integration

package notifications

import (
	"net/http"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// deletedSuite deletes and restores what an event belongs to. Each case has an organization of its own.
type deletedSuite struct{ *suite }

func TestEventsOfDeletedResources(t *testing.T) {
	f := &deletedSuite{newSuite(t)}
	t.Run("environment: hidden from the deletion, back as it was on restore", f.environment)
	t.Run("project: hidden from the deletion, back as it was on restore", f.project)
	t.Run("organization: hidden from the deletion, back as it was on restore", f.organization)
}

// failedEvent is a new organization whose owner has one read event of a failed verification in one environment.
func (f *deletedSuite) failedEvent(t *testing.T, label string) (person, harness.Tenant, notification) {
	t.Helper()
	owner := member(t, harness.SeedTenant(t, label), harness.RoleOwner)
	env := f.brokenEnvironment(t, owner.tenant, "broken")
	f.verify(t, owner.cred, env, false)
	n := f.patch(t, owner, f.only(t, owner, "inbox").Ref, map[string]any{"read": true})
	return owner, env, n
}

// call makes a management call as p that must answer 200.
func (f *deletedSuite) call(t *testing.T, p person, method, path string, body any) {
	t.Helper()
	harness.API(t, f.s, p.cred, method, path, body).RequireStatus(t, http.StatusOK)
}

// assertHidden checks that p cannot see the event, and that its row is kept.
func (f *deletedSuite) assertHidden(t *testing.T, p person, env harness.Tenant, ref string) {
	t.Helper()
	f.assertUnseen(t, p, ref)
	f.assertEmpty(t, p)
	harness.Equal(t, "rows of the event are kept", total(eventRows(t, env)), 1)
}

func (f *deletedSuite) environment(t *testing.T) {
	owner, env, n := f.failedEvent(t, "deleted-env")
	stays := f.brokenEnvironment(t, owner.tenant, "stays")
	f.verify(t, owner.cred, stays, false)
	kept := f.eventOf(t, owner, stays)
	path := harness.ProjectsPath + "/" + env.ProjectID + "/environments/" + env.EnvironmentID

	f.call(t, owner, http.MethodDelete, path, nil)
	harness.Equal(t, "inbox", f.only(t, owner, "inbox"), kept)
	harness.Equal(t, "summary", f.summary(t, owner), summary{Unread: 1, Critical: 1})
	f.assertUnseen(t, owner, n.Ref)
	harness.Equal(t, "rows of the event are kept", total(eventRows(t, env)), 1)
	harness.Equal(t, "read-all changes the visible one only", f.markAllRead(t, owner), 1)

	f.call(t, owner, http.MethodPost, path+"/restore", map[string]any{})
	harness.Equal(t, "restored", f.eventOf(t, owner, env), n)
	harness.Equal(t, "the other", f.eventOf(t, owner, stays), with(kept, true, false))
}

func (f *deletedSuite) project(t *testing.T) {
	owner, env, n := f.failedEvent(t, "deleted-project")
	path := harness.ProjectsPath + "/" + env.ProjectID

	f.call(t, owner, http.MethodDelete, path, nil)
	f.assertHidden(t, owner, env, n.Ref)

	f.call(t, owner, http.MethodPost, path+"/restore", map[string]any{})
	harness.Equal(t, "restored", f.only(t, owner, "inbox"), n)
}

func (f *deletedSuite) organization(t *testing.T) {
	owner, env, n := f.failedEvent(t, "deleted-org")

	f.call(t, owner, http.MethodDelete, "/api/v1/organization", nil)
	f.assertHidden(t, owner, env, n.Ref)

	f.call(t, owner, http.MethodPost, "/api/v1/organization/restore", map[string]any{"organizationId": env.TenantID})
	f.call(t, owner, http.MethodPost, "/api/v1/auth/organization/set-active", map[string]any{"organizationId": env.TenantID})
	harness.Equal(t, "restored", f.only(t, owner, "inbox"), n)
}
