//go:build integration

package notifications

import (
	"maps"
	"net/http"
	"slices"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// lifecycleSuite walks one quota warning of organization A through the state of one user. The steps share that state
// and run in order.
type lifecycleSuite struct {
	*suite
	actor, other person
	// first is the notification as the actor first read it.
	first notification
}

func TestNotificationLifecycle(t *testing.T) {
	s := newSuite(t)
	f := &lifecycleSuite{suite: s, actor: worldMember(s.w.A, harness.RoleOwner), other: worldMember(s.w.A, harness.RoleMember)}
	f.fill(t, f.actor, warnAt)
	t.Run("list and summary: the warning is unread in the inbox, with every field of the contract and no banner", f.listed)
	t.Run("PATCH read -> read for this user only", f.read)
	t.Run("PATCH unread -> unread again", f.unread)
	t.Run("PATCH archived -> leaves the inbox, stays unread, another member keeps it in theirs", f.archive)
	t.Run("PATCH unarchived -> back in the inbox", f.unarchive)
	t.Run("DELETE -> never listed, counted or changeable again for this user only", f.delete)
	t.Run("read-all marks what the user has unread in the inbox, once", f.readAll)
	t.Run("read-all leaves the archived ones alone", f.readAllSkipsArchived)
}

func (f *lifecycleSuite) listed(t *testing.T) {
	f.first = f.only(t, f.actor, "inbox")
	assertQuota(t, f.first, f.actor.tenant, kindWarn, "info", false)
	harness.Equal(t, "read, archived", [2]bool{f.first.Read, f.first.Archived}, [2]bool{})
	if f.first.Link != "" && f.first.Link[0] != '/' {
		t.Errorf("link %q is neither empty nor a path of the web app", f.first.Link)
	}
	harness.Equal(t, "default box", f.list(t, f.actor, ""), []notification{f.first})
	harness.Equal(t, "archived box", len(f.list(t, f.actor, "?box=archived")), 0)
	harness.Equal(t, "summary", f.summary(t, f.actor), summary{Unread: 1})

	raw := harness.OK[harness.Page[map[string]any]](t, harness.Get(t, f.s, f.actor.cred, route))
	harness.Equal(t, "fields", slices.Sorted(maps.Keys(harness.Only(t, raw.Items, "items"))), []string{
		"actionLabel", "archived", "blocking", "body", "createdAt", "environmentId", "expiresAt", "kind", "lastAt",
		"link", "occurrences", "organizationId", "projectId", "read", "ref", "scope", "severity", "title", "type",
	})
}

func (f *lifecycleSuite) read(t *testing.T) {
	f.changes(t, f.actor, f.other, map[string]any{"read": true}, with(f.first, true, false))
	harness.Equal(t, "read back", f.only(t, f.actor, "inbox"), with(f.first, true, false))
	harness.Equal(t, "summary", f.summary(t, f.actor), summary{})
	harness.Equal(t, "another member", f.only(t, f.other, "inbox"), f.first)
	harness.Equal(t, "summary of another member", f.summary(t, f.other), summary{Unread: 1})
}

func (f *lifecycleSuite) unread(t *testing.T) {
	f.changes(t, f.actor, f.other, map[string]any{"read": false}, f.first)
	harness.Equal(t, "read back", f.only(t, f.actor, "inbox"), f.first)
	harness.Equal(t, "summary", f.summary(t, f.actor), summary{Unread: 1})
}

func (f *lifecycleSuite) archive(t *testing.T) {
	// Archiving does not change read.
	f.changes(t, f.actor, f.other, map[string]any{"archived": true}, with(f.first, false, true))
	harness.Equal(t, "inbox", len(f.list(t, f.actor, "?box=inbox")), 0)
	harness.Equal(t, "archived box", f.only(t, f.actor, "archived"), with(f.first, false, true))
	harness.Equal(t, "summary counts the inbox only", f.summary(t, f.actor), summary{})
	harness.Equal(t, "another member", f.only(t, f.other, "inbox"), f.first)
	harness.Equal(t, "archived box of another member", len(f.list(t, f.other, "?box=archived")), 0)
}

func (f *lifecycleSuite) unarchive(t *testing.T) {
	f.changes(t, f.actor, f.other, map[string]any{"archived": false}, f.first)
	harness.Equal(t, "inbox", f.only(t, f.actor, "inbox"), f.first)
	harness.Equal(t, "archived box", len(f.list(t, f.actor, "?box=archived")), 0)
	harness.Equal(t, "summary", f.summary(t, f.actor), summary{Unread: 1})
}

func (f *lifecycleSuite) delete(t *testing.T) {
	f.persists(t, f.actor, f.other, func() {
		r := harness.API(t, f.s, f.actor.cred, http.MethodDelete, itemRoute(f.first.Ref), nil).RequireStatus(t, http.StatusNoContent)
		harness.Equal(t, "body", string(r.Body), "")
	})
	harness.Equal(t, "inbox", len(f.list(t, f.actor, "?box=inbox")), 0)
	harness.Equal(t, "archived box", len(f.list(t, f.actor, "?box=archived")), 0)
	harness.Equal(t, "summary", f.summary(t, f.actor), summary{})
	state := stateOf(t, f.actor)
	for _, c := range []struct {
		method string
		body   any
	}{{http.MethodPatch, map[string]any{"read": false}}, {http.MethodDelete, nil}} {
		r := harness.API(t, f.s, f.actor.cred, c.method, itemRoute(f.first.Ref), c.body)
		harness.AssertCode(t, r, http.StatusNotFound, "NOT_FOUND")
	}
	harness.Equal(t, "rows after the refusals", stateOf(t, f.actor), state)
	harness.Equal(t, "another member", f.only(t, f.other, "inbox"), f.first)
}

func (f *lifecycleSuite) readAll(t *testing.T) {
	// The deleted notification is not there to be marked.
	harness.Equal(t, "updated after delete", f.markAllRead(t, f.actor), 0)
	f.persists(t, f.other, f.actor, func() {
		harness.Equal(t, "updated", f.markAllRead(t, f.other), 1)
	})
	harness.Equal(t, "read back", f.only(t, f.other, "inbox"), with(f.first, true, false))
	harness.Equal(t, "summary", f.summary(t, f.other), summary{})
	harness.Equal(t, "updated again", f.markAllRead(t, f.other), 0)
	third := member(t, f.actor.tenant, harness.RoleViewer)
	harness.Equal(t, "a third member still has it unread", f.only(t, third, "inbox"), f.first)
}

func (f *lifecycleSuite) readAllSkipsArchived(t *testing.T) {
	p := member(t, f.actor.tenant, harness.RoleAdmin)
	f.patch(t, p, f.first.Ref, map[string]any{"archived": true})
	state := stateOf(t, p)
	harness.Equal(t, "updated", f.markAllRead(t, p), 0)
	harness.Equal(t, "rows", stateOf(t, p), state)
	harness.Equal(t, "archived box", f.only(t, p, "archived"), with(f.first, false, true))
}
