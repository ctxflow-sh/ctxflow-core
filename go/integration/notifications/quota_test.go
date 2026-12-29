//go:build integration

package notifications

import (
	"net/http"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// quotaSuite takes one organization from below the warning to the hard cap. The steps run in order.
type quotaSuite struct {
	*suite
	actor, other person
	warn, over   notification
}

func TestQuotaStates(t *testing.T) {
	s := newSuite(t)
	tenant := harness.SeedTenant(t, "quota-states")
	f := &quotaSuite{suite: s, actor: member(t, tenant, harness.RoleOwner), other: member(t, tenant, harness.RoleMember)}
	t.Run("below warnAt there is no notification", f.below)
	t.Run("at warnAt: quota.warn, info; archived, it stays so while the key is the same, up to the quota", f.warned)
	t.Run("over the quota: quota.over comes unread, quota.warn is gone from every box and answers 404", f.exceeded)
	t.Run("at the hard cap: quota.cap alone, critical and blocking, in the banner", f.capped)
	t.Run("a blocking notification answers 409 to archive and delete and nothing changes", f.blockingStays)
	t.Run("a blocking notification can be marked read and unread, and stays in the banner", f.blockingReadState)
}

func (f *quotaSuite) below(t *testing.T) {
	f.fill(t, f.actor, warnAt-1)
	harness.Equal(t, "inbox", len(f.list(t, f.actor, "")), 0)
	harness.Equal(t, "summary", f.summary(t, f.actor), summary{})
}

func (f *quotaSuite) warned(t *testing.T) {
	f.fill(t, f.actor, warnAt)
	f.warn = f.only(t, f.actor, "inbox")
	assertQuota(t, f.warn, f.actor.tenant, kindWarn, "info", false)
	harness.Equal(t, "summary", f.summary(t, f.actor), summary{Unread: 1})
	f.patch(t, f.actor, f.warn.Ref, map[string]any{"archived": true})

	// At the quota, not over it, it is the same warning.
	f.fill(t, f.actor, quota)
	harness.Equal(t, "inbox", len(f.list(t, f.actor, "")), 0)
	harness.Equal(t, "archived box", f.only(t, f.actor, "archived"), with(f.warn, false, true))
}

func (f *quotaSuite) exceeded(t *testing.T) {
	f.fill(t, f.actor, quota+1)
	f.over = f.only(t, f.actor, "inbox")
	assertQuota(t, f.over, f.actor.tenant, kindOver, "warning", false)
	harness.Equal(t, "read, archived", [2]bool{f.over.Read, f.over.Archived}, [2]bool{})
	if f.over.Ref == f.warn.Ref {
		t.Error("quota.over has the ref of quota.warn")
	}
	harness.Equal(t, "archived box", len(f.list(t, f.actor, "?box=archived")), 0)
	harness.Equal(t, "summary", f.summary(t, f.actor), summary{Unread: 1})
	f.assertGone(t, f.warn.Ref)
}

// assertGone checks that a condition that is no longer true answers 404 and writes nothing.
func (f *quotaSuite) assertGone(t *testing.T, ref string) {
	t.Helper()
	state := stateOf(t, f.actor)
	r := harness.API(t, f.s, f.actor.cred, http.MethodPatch, itemRoute(ref), map[string]any{"read": true})
	harness.AssertCode(t, r, http.StatusNotFound, "NOT_FOUND")
	harness.Equal(t, "rows", stateOf(t, f.actor), state)
}

func (f *quotaSuite) capped(t *testing.T) {
	f.fill(t, f.actor, hardCap)
	blocking := f.only(t, f.actor, "inbox")
	assertQuota(t, blocking, f.actor.tenant, kindCap, "critical", true)
	harness.Equal(t, "read, archived", [2]bool{blocking.Read, blocking.Archived}, [2]bool{})
	harness.Equal(t, "summary", f.summary(t, f.actor), summary{Unread: 1, Critical: 1, Banner: &blocking})
	harness.Equal(t, "severity=critical", f.list(t, f.actor, "?severity=critical"), []notification{blocking})
	harness.Equal(t, "severity=warning", len(f.list(t, f.actor, "?severity=warning")), 0)
	f.assertGone(t, f.over.Ref)
}

func (f *quotaSuite) blockingStays(t *testing.T) {
	blocking := f.only(t, f.actor, "inbox")
	for _, c := range []struct {
		name, method string
		body         any
	}{
		{"archive", http.MethodPatch, map[string]any{"archived": true}},
		{"read and archive", http.MethodPatch, map[string]any{"read": true, "archived": true}},
		{"delete", http.MethodDelete, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			state, snapshot := stateOf(t, f.actor), harness.SnapshotTenant(t, f.actor.tenant.TenantID)
			r := harness.API(t, f.s, f.actor.cred, c.method, itemRoute(blocking.Ref), c.body)
			harness.AssertCode(t, r, http.StatusConflict, "CONFLICT")
			harness.Equal(t, "rows", stateOf(t, f.actor), state)
			harness.AssertUnchanged(t, f.actor.tenant.TenantID, snapshot)
			harness.Equal(t, "read back", f.only(t, f.actor, "inbox"), blocking)
		})
	}
}

func (f *quotaSuite) blockingReadState(t *testing.T) {
	blocking := f.only(t, f.actor, "inbox")
	read := with(blocking, true, false)
	f.changes(t, f.actor, f.other, map[string]any{"read": true}, read)
	harness.Equal(t, "read back", f.only(t, f.actor, "inbox"), read)
	harness.Equal(t, "summary once read", f.summary(t, f.actor), summary{Banner: &read})
	harness.Equal(t, "another member", f.summary(t, f.other), summary{Unread: 1, Critical: 1, Banner: &blocking})
	f.changes(t, f.actor, f.other, map[string]any{"read": false}, blocking)
	harness.Equal(t, "summary once unread", f.summary(t, f.actor), summary{Unread: 1, Critical: 1, Banner: &blocking})
}
