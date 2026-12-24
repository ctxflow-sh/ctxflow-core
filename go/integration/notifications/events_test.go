//go:build integration

package notifications

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// The stored event of a failed chain verification.
const (
	kindVerify = "ledger.verify_failed"
	// criticalTTL is how long a critical event lives after it last happened.
	criticalTTL = 90 * 24 * time.Hour
)

// intactEnvironment adds an environment to the project of tenant whose ledger holds one span.
func (f *suite) intactEnvironment(t *testing.T, tenant harness.Tenant, label string) harness.Tenant {
	t.Helper()
	env := harness.SeedEnvironment(t, tenant, label)
	harness.IngestSpans(t, f.s, env, harness.WireSpan(harness.WireSpanOptions{TraceID: harness.TraceOf(1000), SpanID: harness.SpanOf(1000)}))
	return env
}

// tamper breaks the chain of env. By SQL with the triggers off: the API cannot reach a tampered ledger.
func tamper(t *testing.T, env harness.Tenant) {
	t.Helper()
	harness.ExecWithoutTriggers(t, `update evidence_event set hash = $2 where environment_id = $1
		and seq = (select max(seq) from evidence_event where environment_id = $1)`, env.EnvironmentID, strings.Repeat("f", 64))
}

// brokenEnvironment is an environment of tenant whose verification fails.
func (f *suite) brokenEnvironment(t *testing.T, tenant harness.Tenant, label string) harness.Tenant {
	t.Helper()
	env := f.intactEnvironment(t, tenant, label)
	tamper(t, env)
	return env
}

// verify runs a verification of env as cred to its end and checks whether the chain was found intact.
func (f *suite) verify(t *testing.T, cred harness.Credential, env harness.Tenant, intact bool) {
	t.Helper()
	started := harness.DecodeVerification(t, harness.StartVerification(t, f.s, cred, env.EnvironmentID), http.StatusAccepted)
	final, _ := harness.WaitVerification(t, f.s, cred, env.EnvironmentID, started.ID)
	harness.Equal(t, "status of the verification", final.Status, "succeeded")
	harness.Equal(t, "chain intact", harness.Deref(t, final.Result, "result").OK, intact)
}

// eventRows counts, per table, the rows that name both the kind of the event and env.
func eventRows(t *testing.T, env harness.Tenant) map[string]int {
	t.Helper()
	counts := map[string]int{}
	for table, rows := range harness.RowsMentioning(t, kindVerify) {
		for _, row := range rows {
			if strings.Contains(row, env.EnvironmentID) {
				counts[table]++
			}
		}
	}
	return counts
}

// total is the sum of counts.
func total(counts map[string]int) int {
	n := 0
	for _, c := range counts {
		n += c
	}
	return n
}

// assertEvent checks the fields of the event of env that do not depend on the user.
func assertEvent(t *testing.T, got notification, env harness.Tenant, occurrences int) {
	t.Helper()
	harness.Equal(t, "kind, type, severity, blocking",
		[4]any{got.Kind, got.Type, got.Severity, got.Blocking}, [4]any{kindVerify, "event", "critical", false})
	harness.Equal(t, "organizationId", harness.Deref(t, got.OrganizationID, "organizationId"), env.TenantID)
	harness.Equal(t, "environmentId", harness.Deref(t, got.EnvironmentID, "environmentId"), env.EnvironmentID)
	harness.Equal(t, "occurrences", got.Occurrences, occurrences)
	lastAt := harness.ParseTime(t, got.LastAt)
	harness.AssertTimeText(t, "expiresAt is 90 days after lastAt", harness.Deref(t, got.ExpiresAt, "expiresAt"), lastAt.Add(criticalTTL))
	if age := time.Since(lastAt); age < -time.Minute || age > 5*time.Minute {
		t.Errorf("lastAt %s is not the time of the failure", got.LastAt)
	}
	if got.Ref == "" || len(got.Ref) > 512 {
		t.Errorf("ref %q is not 1 to 512 characters", got.Ref)
	}
	if got.Link != "" && got.Link[0] != '/' {
		t.Errorf("link %q is neither empty nor a path of the web app", got.Link)
	}
}

// eventOf is the event of env in the inbox of p.
func (f *suite) eventOf(t *testing.T, p person, env harness.Tenant) notification {
	t.Helper()
	return harness.Only(t, harness.Select(f.list(t, p, ""), func(n notification) bool {
		return n.EnvironmentID != nil && *n.EnvironmentID == env.EnvironmentID
	}), "events of the environment in the inbox")
}

// eventSuite walks one event through the state of the user who started the verification. The steps run in order.
type eventSuite struct {
	*suite
	actor, other person
	env          harness.Tenant
	first        notification
}

func TestLedgerEventLifecycle(t *testing.T) {
	s := newSuite(t)
	f := &eventSuite{suite: s, actor: worldMember(s.w.A, harness.RoleOwner), other: worldMember(s.w.A, harness.RoleAdmin)}
	f.env = f.intactEnvironment(t, f.actor.tenant, "lifecycle")
	t.Run("a verification that finds the chain intact records nothing", f.intact)
	t.Run("a failed verification: one critical event, unread in the inbox of the user who started it only", f.failed)
	t.Run("PATCH read -> read", f.read)
	t.Run("PATCH unread -> unread again", f.unread)
	t.Run("PATCH archived -> leaves the inbox", f.archive)
	t.Run("PATCH unarchived -> back in the inbox", f.unarchive)
	t.Run("DELETE -> never listed, counted or changeable again", f.delete)
	t.Run("read-all marks the unread events of the inbox, once, and leaves the archived ones alone", f.readAll)
}

func (f *eventSuite) intact(t *testing.T) {
	f.verify(t, f.actor.cred, f.env, true)
	harness.Equal(t, "event rows", eventRows(t, f.env), map[string]int{})
	f.assertEmpty(t, f.actor)
}

func (f *eventSuite) failed(t *testing.T) {
	tamper(t, f.env)
	f.verify(t, f.actor.cred, f.env, false)
	harness.Equal(t, "rows of the event", total(eventRows(t, f.env)), 1)
	f.first = f.only(t, f.actor, "inbox")
	assertEvent(t, f.first, f.env, 1)
	harness.Equal(t, "createdAt", f.first.CreatedAt, f.first.LastAt)
	harness.Equal(t, "read, archived", [2]bool{f.first.Read, f.first.Archived}, [2]bool{})
	harness.Equal(t, "summary", f.summary(t, f.actor), summary{Unread: 1, Critical: 1})
	f.assertUnseen(t, f.other, f.first.Ref)
	harness.Equal(t, "summary of a member who did not start it", f.summary(t, f.other), summary{})
	f.assertUnseen(t, worldMember(f.w.B, harness.RoleOwner), f.first.Ref)
}

func (f *eventSuite) read(t *testing.T) {
	f.changes(t, f.actor, f.other, map[string]any{"read": true}, with(f.first, true, false))
	harness.Equal(t, "read back", f.only(t, f.actor, "inbox"), with(f.first, true, false))
	harness.Equal(t, "summary", f.summary(t, f.actor), summary{})
}

func (f *eventSuite) unread(t *testing.T) {
	f.changes(t, f.actor, f.other, map[string]any{"read": false}, f.first)
	harness.Equal(t, "read back", f.only(t, f.actor, "inbox"), f.first)
	harness.Equal(t, "summary", f.summary(t, f.actor), summary{Unread: 1, Critical: 1})
}

func (f *eventSuite) archive(t *testing.T) {
	f.changes(t, f.actor, f.other, map[string]any{"archived": true}, with(f.first, false, true))
	harness.Equal(t, "inbox", len(f.list(t, f.actor, "")), 0)
	harness.Equal(t, "archived box", f.only(t, f.actor, "archived"), with(f.first, false, true))
	harness.Equal(t, "summary", f.summary(t, f.actor), summary{})
}

func (f *eventSuite) unarchive(t *testing.T) {
	f.changes(t, f.actor, f.other, map[string]any{"archived": false}, f.first)
	harness.Equal(t, "inbox", f.only(t, f.actor, "inbox"), f.first)
	harness.Equal(t, "archived box", len(f.list(t, f.actor, "?box=archived")), 0)
}

func (f *eventSuite) delete(t *testing.T) {
	f.remove(t, f.actor, f.other, f.first.Ref)
	f.assertEmpty(t, f.actor)
	f.assertUnseen(t, f.actor, f.first.Ref)
}

func (f *eventSuite) readAll(t *testing.T) {
	second := f.brokenEnvironment(t, f.actor.tenant, "read-all")
	archived := f.brokenEnvironment(t, f.actor.tenant, "read-all-archived")
	f.verify(t, f.actor.cred, second, false)
	f.verify(t, f.actor.cred, archived, false)
	kept := with(f.patch(t, f.actor, f.eventOf(t, f.actor, archived).Ref, map[string]any{"archived": true}), false, true)
	want := f.eventOf(t, f.actor, second)

	f.persists(t, f.actor, f.other, func() {
		harness.Equal(t, "updated", f.markAllRead(t, f.actor), 1)
	})
	harness.Equal(t, "read back", f.only(t, f.actor, "inbox"), with(want, true, false))
	harness.Equal(t, "archived box", f.only(t, f.actor, "archived"), kept)
	harness.Equal(t, "summary", f.summary(t, f.actor), summary{})
	harness.Equal(t, "updated again", f.markAllRead(t, f.actor), 0)
}

// dedupSuite repeats a failed verification of an environment. The cases use an environment each.
type dedupSuite struct{ *suite }

func TestLedgerEventDedup(t *testing.T) {
	f := &dedupSuite{newSuite(t)}
	t.Run("a second failure of the environment: one notification, occurrences 2, unread again and back in the inbox", f.repeated)
	t.Run("a user who deleted it keeps it deleted", f.deletedStays)
	t.Run("the recipient is the user who started it, whoever that is; another environment is another event", f.starterOnly)
	t.Run("started by a key: every member of the organization, each with their own state", f.startedByKey)
}

// repeat fails the verification of env again and checks that no second event row appeared.
func (f *dedupSuite) repeat(t *testing.T, cred harness.Credential, env harness.Tenant) {
	t.Helper()
	rows := total(eventRows(t, env))
	// The clock of the times in the API has milliseconds: the second failure must be later.
	time.Sleep(10 * time.Millisecond)
	f.verify(t, cred, env, false)
	if after := total(eventRows(t, env)); after > rows {
		t.Errorf("rows of the event went from %d to %d: the repeat made another one", rows, after)
	}
}

// assertRepeated checks got against the first notification of the same event: same identity, two occurrences, a later
// lastAt, unread and in the inbox.
func assertRepeated(t *testing.T, got, first notification, env harness.Tenant) {
	t.Helper()
	assertEvent(t, got, env, 2)
	harness.Equal(t, "ref and createdAt", [2]string{got.Ref, got.CreatedAt}, [2]string{first.Ref, first.CreatedAt})
	harness.Equal(t, "read, archived", [2]bool{got.Read, got.Archived}, [2]bool{})
	if !harness.ParseTime(t, got.LastAt).After(harness.ParseTime(t, first.LastAt)) {
		t.Errorf("lastAt %s did not move from %s", got.LastAt, first.LastAt)
	}
}

func (f *dedupSuite) repeated(t *testing.T) {
	p := worldMember(f.w.A, harness.RoleOwner)
	env := f.brokenEnvironment(t, p.tenant, "repeated")
	f.verify(t, p.cred, env, false)
	harness.Equal(t, "rows of the event", total(eventRows(t, env)), 1)
	first := f.eventOf(t, p, env)
	f.patch(t, p, first.Ref, map[string]any{"read": true, "archived": true})

	f.repeat(t, p.cred, env)
	got := f.eventOf(t, p, env)
	assertRepeated(t, got, first, env)
	harness.Equal(t, "archived box", len(f.list(t, p, "?box=archived")), 0)
	harness.Equal(t, "summary", f.summary(t, p), summary{Unread: 1, Critical: 1})
}

func (f *dedupSuite) deletedStays(t *testing.T) {
	p := member(t, f.w.A.Tenant, harness.RoleAdmin)
	env := f.brokenEnvironment(t, p.tenant, "deleted-stays")
	f.verify(t, p.cred, env, false)
	ref := f.only(t, p, "inbox").Ref
	f.remove(t, p, worldMember(f.w.A, harness.RoleViewer), ref)

	f.repeat(t, p.cred, env)
	f.assertEmpty(t, p)
	f.assertUnseen(t, p, ref)
}

func (f *dedupSuite) starterOnly(t *testing.T) {
	tenant := harness.SeedTenant(t, "starter-only")
	admin := member(t, tenant, harness.RoleAdmin)
	others := []person{member(t, tenant, harness.RoleOwner), member(t, tenant, harness.RoleMember), member(t, tenant, harness.RoleViewer)}
	one, two := f.brokenEnvironment(t, tenant, "one"), f.brokenEnvironment(t, tenant, "two")
	f.verify(t, admin.cred, one, false)
	f.verify(t, admin.cred, two, false)

	first := f.eventOf(t, admin, one)
	second := f.eventOf(t, admin, two)
	assertEvent(t, first, one, 1)
	assertEvent(t, second, two, 1)
	if first.Ref == second.Ref {
		t.Error("two environments share one ref")
	}
	harness.Equal(t, "summary", f.summary(t, admin), summary{Unread: 2, Critical: 2})
	for _, p := range others {
		f.assertEmpty(t, p)
		f.assertUnseen(t, p, first.Ref)
	}
}

func (f *dedupSuite) startedByKey(t *testing.T) {
	org := f.w.B
	key := harness.Bearer(org.ServiceKeys[harness.RoleAdmin].Secret)
	env := f.brokenEnvironment(t, org.Tenant, "by-key")
	f.verify(t, key, env, false)
	harness.Equal(t, "rows of the event", total(eventRows(t, env)), 1)

	owner, admin := worldMember(org, harness.RoleOwner), worldMember(org, harness.RoleAdmin)
	first := map[harness.Role]notification{}
	for _, role := range harness.OrgRoles {
		p := worldMember(org, role)
		first[role] = f.eventOf(t, p, env)
		assertEvent(t, first[role], env, 1)
		harness.Equal(t, "summary of "+string(role), f.summary(t, p), summary{Unread: 1, Critical: 1})
	}
	f.assertUnseen(t, worldMember(f.w.A, harness.RoleOwner), first[harness.RoleOwner].Ref)

	f.remove(t, owner, admin, first[harness.RoleOwner].Ref)
	f.changes(t, admin, owner, map[string]any{"read": true, "archived": true}, with(first[harness.RoleAdmin], true, true))

	f.repeat(t, key, env)
	f.assertEmpty(t, owner)
	f.assertUnseen(t, owner, first[harness.RoleOwner].Ref)
	for _, role := range []harness.Role{harness.RoleAdmin, harness.RoleMember, harness.RoleViewer} {
		assertRepeated(t, f.eventOf(t, worldMember(org, role), env), first[role], env)
	}
}

// pagedRefs walks the inbox of p with query (which starts with "?") and returns the kind or environment of each item,
// page by page.
func (f *suite) pagedRefs(t *testing.T, p person, query string) [][]string {
	t.Helper()
	var out [][]string
	for _, page := range harness.Pages[notification](t, f.s, p.cred, route+query) {
		out = append(out, labels(page.Items))
	}
	return out
}

// labels names each notification by its environment, or by its kind when it has none.
func labels(items []notification) []string {
	out := []string{}
	for _, n := range items {
		if n.EnvironmentID != nil {
			out = append(out, *n.EnvironmentID)
			continue
		}
		out = append(out, n.Kind)
	}
	return out
}

func TestLedgerEventOrderAndPaging(t *testing.T) {
	f := newSuite(t)
	p := worldMember(f.w.A, harness.RoleOwner)
	var envs []harness.Tenant
	for _, label := range []string{"first", "second", "third"} {
		env := f.brokenEnvironment(t, p.tenant, label)
		f.verify(t, p.cred, env, false)
		envs = append(envs, env)
		time.Sleep(10 * time.Millisecond)
	}
	f.fill(t, p, warnAt)
	first, second, third := envs[0].EnvironmentID, envs[1].EnvironmentID, envs[2].EnvironmentID

	// walk checks the whole list, and that pages of size limit hold at most limit events, conditions only on the first.
	walk := func(t *testing.T, events []string) {
		t.Helper()
		want := append([]string{kindWarn}, events...)
		harness.Equal(t, "one page", labels(f.list(t, p, "")), want)
		for limit, query := range map[int]string{1: "?limit=1", 2: "?limit=2", 3: "?limit=3"} {
			pages := f.pagedRefs(t, p, query)
			harness.Equal(t, "items across the pages of "+query, slices.Concat(pages...), want)
			harness.Equal(t, "first page of "+query, pages[0], want[:limit+1])
			for _, page := range pages[1:] {
				if len(page) > limit {
					t.Errorf("a page of %s holds %d items", query, len(page))
				}
			}
		}
	}

	t.Run("conditions first, then events by lastAt descending, through limit and nextCursor", func(t *testing.T) {
		walk(t, []string{third, second, first})
	})
	t.Run("a repeated event moves to the top of the events", func(t *testing.T) {
		f.verify(t, p.cred, envs[0], false)
		walk(t, []string{first, third, second})
	})
	t.Run("severity and unread filter events, also through the cursor", func(t *testing.T) {
		harness.Equal(t, "critical", slices.Concat(f.pagedRefs(t, p, "?severity=critical&limit=1")...), []string{first, third, second})
		f.patch(t, p, f.eventOf(t, p, envs[2]).Ref, map[string]any{"read": true})
		harness.Equal(t, "unread", slices.Concat(f.pagedRefs(t, p, "?unread=true&limit=1")...), []string{kindWarn, first, second})
		harness.Equal(t, "read", slices.Concat(f.pagedRefs(t, p, "?unread=false&limit=1")...), []string{third})
	})
}
