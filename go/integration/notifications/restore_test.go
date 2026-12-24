//go:build integration

package notifications

import (
	"maps"
	"net/http"
	"testing"
	"time"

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
		f.walk(t, worldMember(s.w.B, harness.RoleOwner))
	})
	t.Run("an event", func(t *testing.T) {
		org := s.w.B
		f := &restoreSuite{suite: s, actor: worldMember(org, harness.RoleOwner), other: worldMember(org, harness.RoleAdmin)}
		// Started by a key, so that every member of the organization gets the event.
		env := f.brokenEnvironment(t, org.Tenant, "restore")
		key := harness.Bearer(org.ServiceKeys[harness.RoleAdmin].Secret)
		f.verify(t, key, env, false)
		f.walk(t, worldMember(s.w.A, harness.RoleOwner))
		t.Run("repeated while deleted: unread and in the inbox after the restore", func(t *testing.T) {
			f.repeatedWhileDeleted(t, key, env)
		})
	})
}

// walk deletes and restores the one notification of the two members, from each box. stranger is a member of the other
// organization.
func (f *restoreSuite) walk(t *testing.T, stranger person) {
	t.Helper()
	first := f.only(t, f.actor, "inbox")
	f.ref = first.Ref
	t.Run("deleted true is refused and nothing changes", func(t *testing.T) {
		f.refused(t, map[string]any{"deleted": true}, http.StatusBadRequest, "VALIDATION")
		harness.Equal(t, "inbox", f.only(t, f.actor, "inbox"), first)
	})
	t.Run("deleted false on a notification that is not deleted: 200 and no change", func(t *testing.T) {
		before, state := harness.SnapshotWorld(t, f.w), stateOf(t, f.actor)
		harness.Equal(t, "answer", f.patch(t, f.actor, f.ref, map[string]any{"deleted": false}), first)
		before.AssertUnchanged(t, f.w)
		harness.Equal(t, "rows of the user", stateOf(t, f.actor), state)
		harness.Equal(t, "inbox", f.only(t, f.actor, "inbox"), first)
	})
	f.remove(t, f.other, f.actor, f.ref)
	for _, c := range []restoreCase{
		{name: "read, in the inbox", read: true, wantRead: true},
		{name: "unread, archived", archived: true, wantArchived: true},
		{name: "unread, in the inbox"},
		{
			name: "read and archived in the body apply after the restore", archived: true,
			body: map[string]any{"read": true, "archived": false}, wantRead: true,
		},
		{
			name: "read alone in the body keeps the archived state", archived: true,
			body: map[string]any{"read": true}, wantRead: true, wantArchived: true,
		},
	} {
		ok := t.Run(c.name, func(t *testing.T) { f.roundTrip(t, stranger, first, c) })
		// The rows share the notification: once a restore fails it stays deleted for the next ones.
		if !ok {
			break
		}
	}
}

// restoreCase is one delete and restore: the state before the delete, what the body of the restore says besides
// deleted false, and the state the notification comes back with.
type restoreCase struct {
	name                   string
	read, archived         bool
	body                   map[string]any
	wantRead, wantArchived bool
}

// roundTrip sets the state of c, deletes the notification, checks what is refused while it is deleted and restores it.
func (f *restoreSuite) roundTrip(t *testing.T, stranger person, first notification, c restoreCase) {
	t.Helper()
	harness.Equal(t, "state before the delete",
		f.patch(t, f.actor, f.ref, map[string]any{"read": c.read, "archived": c.archived}), with(first, c.read, c.archived))
	f.remove(t, f.actor, f.other, f.ref)
	f.assertUnseen(t, f.actor, f.ref)
	for _, body := range []map[string]any{{"read": true}, {"archived": false}} {
		f.refused(t, body, http.StatusNotFound, "NOT_FOUND")
	}
	f.refused(t, map[string]any{"deleted": true}, http.StatusBadRequest, "VALIDATION")
	f.refusedStranger(t, stranger)

	body := map[string]any{"deleted": false}
	maps.Copy(body, c.body)
	want := with(first, c.wantRead, c.wantArchived)
	f.changes(t, f.actor, f.other, body, want)
	box, emptyBox := "inbox", "archived"
	if c.wantArchived {
		box, emptyBox = emptyBox, box
	}
	harness.Equal(t, "read back", f.only(t, f.actor, box), want)
	harness.Equal(t, "the other box", len(f.list(t, f.actor, "?box="+emptyBox)), 0)
	// The summary counts the unread of the inbox; a critical one also counts as such.
	counts := summary{}
	if !c.wantRead && !c.wantArchived {
		counts.Unread = 1
	}
	if first.Severity == "critical" {
		counts.Critical = counts.Unread
	}
	harness.Equal(t, "summary", f.summary(t, f.actor), counts)
	f.assertUnseen(t, f.other, f.ref)
}

// refusedStranger checks that a member of another organization cannot restore the notification.
func (f *restoreSuite) refusedStranger(t *testing.T, stranger person) {
	t.Helper()
	before, state := harness.SnapshotWorld(t, f.w), stateOf(t, f.actor)
	strangerState := stateOf(t, stranger)
	r := harness.API(t, f.s, stranger.cred, http.MethodPatch, itemRoute(f.ref), map[string]any{"deleted": false})
	harness.AssertCode(t, r, http.StatusNotFound, "NOT_FOUND")
	before.AssertUnchanged(t, f.w)
	harness.Equal(t, "rows of the user", stateOf(t, f.actor), state)
	harness.Equal(t, "rows of the stranger", stateOf(t, stranger), strangerState)
}

// repeatedWhileDeleted deletes the read and archived event, fails the verification of env again and restores it.
func (f *restoreSuite) repeatedWhileDeleted(t *testing.T, cred harness.Credential, env harness.Tenant) {
	t.Helper()
	// The rows of the walk may have left it deleted: restoring is what they test, not what this case starts from.
	first := f.patch(t, f.actor, f.ref, map[string]any{"deleted": false, "read": true, "archived": true})
	f.remove(t, f.actor, f.other, f.ref)
	// The clock of the times in the API has milliseconds: the second failure must be later.
	time.Sleep(10 * time.Millisecond)
	f.verify(t, cred, env, false)
	f.assertUnseen(t, f.actor, f.ref)

	got := f.patch(t, f.actor, f.ref, map[string]any{"deleted": false})
	assertRepeated(t, got, first, env)
	harness.Equal(t, "read back", f.only(t, f.actor, "inbox"), got)
	harness.Equal(t, "archived box", len(f.list(t, f.actor, "?box=archived")), 0)
	harness.Equal(t, "summary", f.summary(t, f.actor), summary{Unread: 1, Critical: 1})
	f.assertUnseen(t, f.other, f.ref)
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
