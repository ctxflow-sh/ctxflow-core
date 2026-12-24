//go:build integration

package notifications

import (
	"slices"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

const purgeKind = "notifications.purge"

// The count limits of stored events.
const (
	organizationLimit = 500
	instanceLimit     = 200
	personalLimit     = 100
)

// newPurgeSuite is newSuite with the background jobs off, so that nothing is purged unless a test asks for it.
func newPurgeSuite(t *testing.T) *suite {
	t.Helper()
	return newSuite(t, harness.WithEnv("CTXFLOW_JOBS", "off"))
}

// An expired event is never listed, from the moment it expires, before any purge.
func TestExpiredEventIsHiddenBeforeThePurge(t *testing.T) {
	f := newPurgeSuite(t)
	tenant := harness.SeedTenant(t, "expiry")
	actor := member(t, tenant, harness.RoleOwner)
	org := scopeOf{tenant: tenant.TenantID}
	environment := scopeOf{tenant: tenant.TenantID, project: tenant.ProjectID, environment: tenant.EnvironmentID}
	personal := scopeOf{user: actor.id}

	insertEvent(t, "exp-kept", org, 1, live)
	insertEvent(t, "exp-org", org, 2, live)
	insertEvent(t, "exp-environment", environment, 3, live)
	insertEvent(t, "exp-personal", personal, 4, live)
	insertEvent(t, "exp-archived", org, 5, live)
	insertEvent(t, "exp-born-expired", org, 6, expired)

	// The state is written by SQL: this case is about the lists, not about changing an event.
	eventState(t, actor.id, "exp-archived")
	harness.Exec(t, `update notification_receipt set archived_at = now()
		where notification_id = (select id from notification where title = 'exp-archived')`)

	titles := f.boxTitles(t, actor, "inbox")
	harness.Equal(t, "inbox while live", titles, []string{"exp-kept", "exp-org", "exp-environment", "exp-personal"})
	titles = f.boxTitles(t, actor, "archived")
	harness.Equal(t, "archived box while live", titles, []string{"exp-archived"})

	harness.Exec(t, `update notification set expires_at = now() - interval '1 second' where title = any($1)`,
		[]string{"exp-org", "exp-environment", "exp-personal", "exp-archived"})

	titles = f.boxTitles(t, actor, "inbox")
	harness.Equal(t, "inbox", titles, []string{"exp-kept"})
	titles = f.boxTitles(t, actor, "archived")
	harness.Equal(t, "archived box", len(titles), 0)
	harness.Equal(t, "summary", f.summary(t, actor), summary{Unread: 1, Critical: 1})
	// Nothing was purged: the rows are still there while they are hidden.
	harness.Equal(t, "stored events", count(t, "notification", `title like 'exp-%'`), 6)
}

// purgeWorld is what one purge run finds: organization A, the instance and one user above their limits, expired events
// and old condition states; another user and organization B exactly at their limits.
type purgeWorld struct {
	*suite
	actor, other   person
	full, atLimit  harness.Member
	warnRef        string
	aIDs, bIDs     []string
	instance       []string
	fullIDs, atIDs []string
}

func seedPurgeWorld(t *testing.T) *purgeWorld {
	t.Helper()
	f := newPurgeSuite(t)
	a, b := f.w.A.Tenant, f.w.B.Tenant
	w := &purgeWorld{
		suite: f, actor: worldMember(f.w.A, harness.RoleOwner), other: worldMember(f.w.A, harness.RoleMember),
		full: harness.SeedUser(t), atLimit: harness.SeedUser(t),
	}

	// Condition state written by the API: the actor archives the quota warning, another member reads it.
	f.fill(t, w.actor, warnAt)
	w.warnRef = f.only(t, w.actor, "inbox").Ref
	f.patch(t, w.actor, w.warnRef, map[string]any{"archived": true})
	f.patch(t, w.other, w.warnRef, map[string]any{"read": true})
	harness.Exec(t, `update notification_receipt set updated_at = now() - interval '181 days' where user_id = $1`, w.actor.id)

	// Organization A, 3 above its limit: events of the organization, of an environment and addressed to a member count
	// together.
	w.aIDs = insertEvents(t, "a", organizationLimit+3, 0, live,
		scopeOf{tenant: a.TenantID},
		scopeOf{tenant: a.TenantID, project: a.ProjectID, environment: a.EnvironmentID},
		scopeOf{tenant: a.TenantID, user: w.other.id})
	w.instance = insertEvents(t, "instance", instanceLimit+2, 0, live, scopeOf{})
	w.fullIDs = insertEvents(t, "full", personalLimit+2, 0, live, scopeOf{user: w.full.UserID})
	w.atIDs = insertEvents(t, "at-limit", personalLimit, 0, live, scopeOf{user: w.atLimit.UserID})
	w.bIDs = insertEvents(t, "b", organizationLimit, 0, live, scopeOf{tenant: b.TenantID})
	// An expired event newer than every live one of a user at the limit: expired events are removed first, so it does
	// not count and no live one is removed.
	insertEvent(t, "at-limit-expired", scopeOf{user: w.atLimit.UserID}, 0, expired)
	// More expired events than one step of the purge deletes, older than the live ones.
	const old = 40 * 24 * 60
	insertEvents(t, "a-expired", 1200, old, expired, scopeOf{tenant: a.TenantID})
	insertEvents(t, "instance-expired", 2, old, expired, scopeOf{})
	insertEvents(t, "full-expired", 2, old, expired, scopeOf{user: w.full.UserID})

	for _, id := range []string{"a-1", "a-502", "a-expired-1"} {
		eventState(t, w.actor.id, id)
	}
	eventState(t, w.actor.id, "instance-201")
	eventState(t, w.full.UserID, "full-101")
	eventState(t, w.full.UserID, "full-1")
	eventState(t, f.w.B.UserIDs[harness.RoleOwner], "b-500")
	// The state of an event is not the state of a condition: it stays with its event however old it is.
	harness.Exec(t, `update notification_receipt set updated_at = now() - interval '181 days'
		where notification_id = (select id from notification where title = 'a-1')`)

	conditionState(t, w.actor.id, a.TenantID, "quota.over:"+a.TenantID+":2000-01", 181)
	conditionState(t, w.actor.id, a.TenantID, "quota.over:"+a.TenantID+":2000-02", 179)
	conditionState(t, w.actor.id, "", "license.grace:2000-01-01", 181)
	conditionState(t, w.full.UserID, "", "email.unverified:"+w.full.UserID, 181)
	conditionState(t, f.w.B.UserIDs[harness.RoleOwner], b.TenantID, "quota.over:"+b.TenantID+":2000-01", 179)
	return w
}

// sorted is ids in the byte order that eventsWhere answers with.
func sorted(ids []string) []string { return slices.Sorted(slices.Values(ids)) }

// One run of notifications.purge deletes the expired events, the events above each count limit (oldest lastAt first),
// the condition states not changed for 180 days and the states of the deleted events; nothing else.
func TestPurgeRun(t *testing.T) {
	w := seedPurgeWorld(t)
	b := w.w.B.Tenant.TenantID
	bBefore := harness.SnapshotTenant(t, b)

	run := harness.RunInstanceKind(t, w.s, purgeKind)

	t.Run("the route answers the finished execution of the instance", func(t *testing.T) {
		harness.Equal(t, "kind, status, error", [3]string{run.Kind, run.Status, run.Error}, [3]string{purgeKind, "succeeded", ""})
		harness.Equal(t, "scope", [3]string{run.Scope.TenantID, run.Scope.ProjectID, run.Scope.EnvironmentID}, [3]string{})
		if run.FinishedAt == nil {
			t.Error("the execution has no finishedAt")
		}
	})
	t.Run("no expired event is left, more than one step of them", func(t *testing.T) {
		harness.Equal(t, "expired events", count(t, "notification", `expires_at <= now()`), 0)
	})
	t.Run("500 per organization, the oldest lastAt removed first", func(t *testing.T) {
		harness.Equal(t, "organization A", eventsWhere(t, `tenant_id = $1`, w.w.A.Tenant.TenantID), sorted(w.aIDs[:organizationLimit]))
	})
	t.Run("200 instance events", func(t *testing.T) {
		harness.Equal(t, "instance", eventsWhere(t, `tenant_id is null and user_id is null`), sorted(w.instance[:instanceLimit]))
	})
	t.Run("100 personal events per user", func(t *testing.T) {
		harness.Equal(t, "above the limit", eventsWhere(t, `tenant_id is null and user_id = $1`, w.full.UserID), sorted(w.fullIDs[:personalLimit]))
		harness.Equal(t, "at the limit, the newer expired one not counted", eventsWhere(t, `tenant_id is null and user_id = $1`, w.atLimit.UserID), sorted(w.atIDs))
	})
	t.Run("the state of a deleted event goes with it, the others stay", w.eventStates)
	t.Run("condition states not changed for 180 days are gone", w.conditionStates)
	t.Run("organization B, at its limit, is unchanged", func(t *testing.T) {
		harness.AssertUnchanged(t, b, bBefore)
		harness.Equal(t, "events of B", eventsWhere(t, `tenant_id = $1`, b), sorted(w.bIDs))
	})
	t.Run("read back: the lists hold what is left, and the old state reads as new", w.readBack)
}

// users are the users this case seeds states for. The database holds the rows of the other cases of the package too,
// which the purge must keep, so the assertions on states read only these.
func (w *purgeWorld) users() []string {
	return []string{w.actor.id, w.other.id, w.full.UserID, w.atLimit.UserID, w.w.B.UserIDs[harness.RoleOwner]}
}

func (w *purgeWorld) eventStates(t *testing.T) {
	bOwner := w.w.B.UserIDs[harness.RoleOwner]
	harness.Equal(t, "states of events", statesOfEvents(t, `r.user_id = any($1)`, w.users()),
		sorted([]string{w.actor.id + " a-1", w.full.UserID + " full-1", bOwner + " b-500"}))
}

func (w *purgeWorld) conditionStates(t *testing.T) {
	a, b := w.w.A.Tenant.TenantID, w.w.B.Tenant.TenantID
	// The seeded keys: the ones of the year 2000 and the personal one, not the quota warning of this month.
	keys := harness.Rows[string](t, `select condition_key from notification_receipt
		where user_id = any($1) and (condition_key like '%:2000-%' or condition_key like 'email.unverified%')
		order by condition_key collate "C"`, w.users())
	harness.Equal(t, "seeded condition states", keys,
		sorted([]string{"quota.over:" + a + ":2000-02", "quota.over:" + b + ":2000-01"}))
	harness.Equal(t, "states of the actor: the one of 179 days",
		count(t, "notification_receipt", `user_id = $1 and condition_key is not null`, w.actor.id), 1)
	harness.Equal(t, "states of the other member: the recent one",
		count(t, "notification_receipt", `user_id = $1 and condition_key is not null`, w.other.id), 1)
}

func (w *purgeWorld) readBack(t *testing.T) {
	// The actor sees the events of the organization and of the environment, not the ones addressed to another member:
	// insertEvents gave those every third name.
	var visible []string
	for i, id := range w.aIDs[:organizationLimit] {
		if (i+1)%3 != 0 {
			visible = append(visible, id)
		}
	}
	titles := w.boxTitles(t, w.actor, "inbox")
	harness.Equal(t, "events of the actor", titles, visible)
	titles = w.boxTitles(t, person{id: w.full.UserID, cred: harness.Credential{Cookie: w.full.Cookie}}, "inbox")
	harness.Equal(t, "events of the user above the limit", titles, w.fullIDs[:personalLimit])

	// The quota warning the actor had archived is unread in the inbox again; the other member still has it read.
	first := w.list(t, w.actor, "?severity=info")
	harness.Equal(t, "quota warning of the actor", [3]any{first[0].Ref, first[0].Read, first[0].Archived}, [3]any{w.warnRef, false, false})
	kept := harness.Find(t, harness.OK[harness.Page[notification]](t, harness.Get(t, w.s, w.other.cred, route+"?severity=info")).Items,
		"quota warning of the other member", func(n notification) bool { return n.Ref == w.warnRef })
	harness.Equal(t, "read", kept.Read, true)
}
