//go:build integration

package notifications

import (
	"net/http"
	"strings"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// errorSuite holds both organizations of the world at the warning, so each has a notification of its own.
type errorSuite struct {
	*suite
	owner person
	// ref is the notification of organization A.
	ref string
}

// call is one request of the notification API.
type call struct {
	name, method, path string
	body               any
}

// everyOperation is the five operations of the API, the item ones on ref.
func everyOperation(ref string) []call {
	return []call{
		{"listNotifications", http.MethodGet, route, nil},
		{"getNotificationSummary", http.MethodGet, route + "/summary", nil},
		{"updateNotification", http.MethodPatch, itemRoute(ref), map[string]any{"read": true}},
		{"deleteNotification", http.MethodDelete, itemRoute(ref), nil},
		{"readAllNotifications", http.MethodPost, route + "/read-all", nil},
	}
}

func TestNotificationErrors(t *testing.T) {
	s := newSuite(t)
	f := &errorSuite{suite: s, owner: worldMember(s.w.A, harness.RoleOwner)}
	f.fill(t, f.owner, warnAt)
	f.fill(t, worldMember(s.w.B, harness.RoleOwner), warnAt)
	f.ref = f.only(t, f.owner, "inbox").Ref
	t.Run("every role sees the quota and keeps its own read state", f.everyRole)
	t.Run("a service key of each role and a personal token -> 403", f.keys)
	t.Run("no session -> 401", f.noSession)
	t.Run("a session whose user left the active organization -> 403", f.formerMember)
	t.Run("the ref of another organization -> 404", f.otherOrganization)
	t.Run("invalid input -> 400", f.invalidInput)
}

func (f *errorSuite) everyRole(t *testing.T) {
	for _, role := range harness.OrgRoles {
		t.Run(string(role), func(t *testing.T) {
			p := worldMember(f.w.A, role)
			n := f.only(t, p, "inbox")
			assertQuota(t, n, p.tenant, kindWarn, "info", false)
			harness.Equal(t, "unread before this role marks it", n.Read, false)
			harness.Equal(t, "summary", f.summary(t, p), summary{Unread: 1})
			harness.Equal(t, "answer", f.patch(t, p, n.Ref, map[string]any{"read": true}), with(n, true, false))
		})
	}
}

// refused makes the call as cred, checks the envelope and that nothing changed in either organization nor in what the
// database holds about user.
func (f *errorSuite) refused(t *testing.T, cred harness.Credential, user person, c call, status int, code string) {
	t.Helper()
	before, state := harness.SnapshotWorld(t, f.w), stateOf(t, user)
	harness.AssertCode(t, harness.API(t, f.s, cred, c.method, c.path, c.body), status, code)
	before.AssertUnchanged(t, f.w)
	harness.Equal(t, "rows of the user", stateOf(t, user), state)
}

// refusedEverywhere is refused for every operation of the API.
func (f *errorSuite) refusedEverywhere(t *testing.T, cred harness.Credential, user person, status int, code string) {
	t.Helper()
	for _, c := range everyOperation(f.ref) {
		t.Run(c.name, func(t *testing.T) { f.refused(t, cred, user, c, status, code) })
	}
}

func (f *errorSuite) keys(t *testing.T) {
	for _, c := range harness.APICredentials(f.w.A) {
		if c.Credential.Bearer == "" {
			continue
		}
		t.Run(c.Name, func(t *testing.T) {
			f.refusedEverywhere(t, c.Credential, f.owner, http.StatusForbidden, "FORBIDDEN")
		})
	}
}

func (f *errorSuite) noSession(t *testing.T) {
	f.refusedEverywhere(t, harness.Anonymous, f.owner, http.StatusUnauthorized, "UNAUTHORIZED")
}

func (f *errorSuite) formerMember(t *testing.T) {
	p := member(t, f.w.A.Tenant, harness.RoleAdmin)
	// By SQL: removing a member through the API also moves their sessions, and the session must keep the organization.
	harness.Exec(t, `delete from member where organization_id = $1 and user_id = $2`, p.tenant.TenantID, p.id)
	f.refusedEverywhere(t, p.cred, p, http.StatusForbidden, "FORBIDDEN")
}

func (f *errorSuite) otherOrganization(t *testing.T) {
	stranger := worldMember(f.w.B, harness.RoleOwner)
	own := f.only(t, stranger, "inbox")
	harness.Equal(t, "the list of B holds B only", harness.Deref(t, own.OrganizationID, "organizationId"), stranger.tenant.TenantID)
	if own.Ref == f.ref {
		t.Fatal("both organizations have the same ref")
	}
	before := f.only(t, f.owner, "inbox")
	for _, c := range []call{
		{"read", http.MethodPatch, itemRoute(f.ref), map[string]any{"read": false}},
		{"archive", http.MethodPatch, itemRoute(f.ref), map[string]any{"archived": true}},
		{"delete", http.MethodDelete, itemRoute(f.ref), nil},
	} {
		t.Run(c.name, func(t *testing.T) { f.refused(t, stranger.cred, stranger, c, http.StatusNotFound, "NOT_FOUND") })
	}
	harness.Equal(t, "notification of A", f.only(t, f.owner, "inbox"), before)
	harness.Equal(t, "notification of B", f.only(t, stranger, "inbox"), own)
}

func (f *errorSuite) invalidInput(t *testing.T) {
	long := strings.Repeat("a", 513)
	for _, c := range []call{
		{"limit 0", http.MethodGet, route + "?limit=0", nil},
		{"limit 101", http.MethodGet, route + "?limit=101", nil},
		{"cursor that does not decode", http.MethodGet, route + "?cursor=%21not-a-cursor%21", nil},
		{"cursor over 512 characters", http.MethodGet, route + "?cursor=" + long, nil},
		{"PATCH with a ref over 512 characters", http.MethodPatch, itemRoute(long), map[string]any{"read": true}},
		{"DELETE with a ref over 512 characters", http.MethodDelete, itemRoute(long), nil},
		{"PATCH with an empty body", http.MethodPatch, itemRoute(f.ref), map[string]any{}},
	} {
		t.Run(c.name, func(t *testing.T) { f.refused(t, f.owner.cred, f.owner, c, http.StatusBadRequest, "VALIDATION") })
	}
	t.Run("an unknown ref of 512 characters is not too long: 404", func(t *testing.T) {
		c := call{"unknown ref", http.MethodDelete, itemRoute(long[:512]), nil}
		f.refused(t, f.owner.cred, f.owner, c, http.StatusNotFound, "NOT_FOUND")
	})
}
