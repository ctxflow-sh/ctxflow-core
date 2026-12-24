//go:build integration

package notifications

import (
	"net/http"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// restoreSuite undoes the delete of a notification that two members of one organization both deleted. The other
// organization of the world has a notification of the same sort, which stays as it is.
type restoreSuite struct {
	*suite
	actor, other person
	ref          string
}

func TestNotificationRestore(t *testing.T) {
	s := newSuite(t)
	t.Run("a condition", func(t *testing.T) {
		f := &restoreSuite{suite: s, actor: worldMember(s.w.A, harness.RoleOwner), other: worldMember(s.w.A, harness.RoleMember)}
		f.fill(t, f.actor, warnAt)
		f.walk(t)
	})
	t.Run("an event", func(t *testing.T) {
		org := s.w.B
		f := &restoreSuite{suite: s, actor: worldMember(org, harness.RoleOwner), other: worldMember(org, harness.RoleAdmin)}
		// Started by a key, so that every member of the organization gets the event.
		env := f.brokenEnvironment(t, org.Tenant, "restore")
		f.verify(t, harness.Bearer(org.ServiceKeys[harness.RoleAdmin].Secret), env, false)
		f.walk(t)
	})
}

// walk deletes and restores the one notification of the two members, from each box.
func (f *restoreSuite) walk(t *testing.T) {
	t.Helper()
	first := f.only(t, f.actor, "inbox")
	f.ref = first.Ref
	t.Run("deleted true is refused and nothing changes", func(t *testing.T) {
		f.refused(t, map[string]any{"deleted": true}, http.StatusBadRequest, "VALIDATION")
		harness.Equal(t, "inbox", f.only(t, f.actor, "inbox"), first)
	})
	f.remove(t, f.other, f.actor, f.ref)
	for _, c := range []struct {
		name, box, emptyBox string
		read, archived      bool
		unread              int
	}{
		{"read, in the inbox", "inbox", "archived", true, false, 0},
		{"unread, archived", "archived", "inbox", false, true, 0},
		{"unread, in the inbox", "inbox", "archived", false, false, 1},
	} {
		ok := t.Run(c.name, func(t *testing.T) {
			want := with(first, c.read, c.archived)
			harness.Equal(t, "state before the delete",
				f.patch(t, f.actor, f.ref, map[string]any{"read": c.read, "archived": c.archived}), want)
			f.remove(t, f.actor, f.other, f.ref)
			f.assertUnseen(t, f.actor, f.ref)
			for _, body := range []map[string]any{{"read": true}, {"archived": false}} {
				f.refused(t, body, http.StatusNotFound, "NOT_FOUND")
			}

			f.changes(t, f.actor, f.other, map[string]any{"deleted": false}, want)
			harness.Equal(t, "read back", f.only(t, f.actor, c.box), want)
			harness.Equal(t, "the other box", len(f.list(t, f.actor, "?box="+c.emptyBox)), 0)
			// A critical notification also counts as such while it is unread in the inbox.
			counts := summary{Unread: c.unread}
			if first.Severity == "critical" {
				counts.Critical = c.unread
			}
			harness.Equal(t, "summary", f.summary(t, f.actor), counts)
			f.assertUnseen(t, f.other, f.ref)
		})
		// The rows share the notification: once a restore fails it stays deleted for the next ones.
		if !ok {
			break
		}
	}
}

// refused patches the notification as the actor and checks the envelope and that nothing changed.
func (f *restoreSuite) refused(t *testing.T, body map[string]any, status int, code string) {
	t.Helper()
	before, state := harness.SnapshotWorld(t, f.w), stateOf(t, f.actor)
	r := harness.API(t, f.s, f.actor.cred, http.MethodPatch, itemRoute(f.ref), body)
	harness.AssertCode(t, r, status, code)
	before.AssertUnchanged(t, f.w)
	harness.Equal(t, "rows of the user", stateOf(t, f.actor), state)
}
