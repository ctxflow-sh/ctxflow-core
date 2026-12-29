//go:build integration

package notifications

import (
	"fmt"
	"testing"

	"github.com/google/uuid"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// The stored events and per-user states that these helpers write are states the API cannot reach (no request creates an
// event, dates one in the past or writes hundreds of them), so they are inserted by SQL with the agreed data model
// (TESTING.md §5). Each seeded event has a name in its title, which matches a list read through the API to the rows; its id
// is a UUID, which the cursor of the list takes.

// scopeOf is who a stored event belongs to; an empty field is NULL (no organization: instance or personal).
type scopeOf struct {
	tenant, project, environment, user string
}

// lifetime is when a seeded event expires, relative to now.
type lifetime string

const (
	live    lifetime = "30 days"
	expired lifetime = "-1 hour"
)

// insertEvent stores the event name in scope, last seen minutesAgo minutes ago. A higher minutesAgo is an older lastAt
// and a newer createdAt, so that an order by creation is not an order by lastAt.
func insertEvent(t *testing.T, name string, scope scopeOf, minutesAgo int, ends lifetime) {
	t.Helper()
	insertNamed(t, []string{name}, []int{minutesAgo}, scope, ends)
}

// insertNamed stores one event of scope per name, the n-th last seen minutesAgo[n] minutes ago.
func insertNamed(t *testing.T, names []string, minutesAgo []int, scope scopeOf, ends lifetime) {
	t.Helper()
	ids := make([]string, 0, len(names))
	for range names {
		ids = append(ids, uuid.NewString())
	}
	harness.Exec(t, `insert into notification (id, tenant_id, project_id, environment_id, user_id, kind, severity,
			dedup_key, title, created_at, last_at, expires_at)
		select e.id, nullif($4, ''), nullif($5, ''), nullif($6, ''), nullif($7, ''), 'ledger.verify_failed', 'critical',
			'', e.name, now() - interval '60 days' + make_interval(mins => e.ago), now() - make_interval(mins => e.ago),
			now() + $8::interval
		from unnest($1::text[], $2::text[], $3::int[]) e(id, name, ago)`,
		ids, names, minutesAgo, scope.tenant, scope.project, scope.environment, scope.user, string(ends))
}

// insertEvents stores count events <prefix>-1 (the newest) to <prefix>-<count> (the oldest) and returns their names.
// The i-th is last seen offset+i minutes ago and belongs to the i-th of scopes, in turn.
func insertEvents(t *testing.T, prefix string, count, offset int, ends lifetime, scopes ...scopeOf) []string {
	t.Helper()
	all := make([]string, 0, count)
	names, ages := make([][]string, len(scopes)), make([][]int, len(scopes))
	for i := 1; i <= count; i++ {
		name, n := fmt.Sprintf("%s-%d", prefix, i), (i-1)%len(scopes)
		all = append(all, name)
		names[n], ages[n] = append(names[n], name), append(ages[n], offset+i)
	}
	for n, scope := range scopes {
		insertNamed(t, names[n], ages[n], scope, ends)
	}
	return all
}

// eventState stores that userID read the event name, with the organization of the event.
func eventState(t *testing.T, userID, name string) {
	t.Helper()
	harness.Exec(t, `insert into notification_receipt (user_id, tenant_id, notification_id, read_at)
		select $1, tenant_id, id, now() from notification where title = $2`, userID, name)
}

// conditionState stores that userID read the condition key, last changed daysAgo days ago; an empty tenantID is an
// instance or personal condition.
func conditionState(t *testing.T, userID, tenantID, key string, daysAgo int) {
	t.Helper()
	harness.Exec(t, `insert into notification_receipt (user_id, tenant_id, condition_key, read_at, updated_at)
		values ($1, nullif($2, ''), $3, now(), now() - make_interval(days => $4))`, userID, tenantID, key, daysAgo)
}

// eventsWhere lists the names of the stored events that match where, sorted.
func eventsWhere(t *testing.T, where string, args ...any) []string {
	t.Helper()
	return harness.Rows[string](t, `select title from notification where `+where+` order by title collate "C"`, args...)
}

// statesOfEvents lists "<user> <event name>" for the per-user states of events that match where, sorted.
func statesOfEvents(t *testing.T, where string, args ...any) []string {
	t.Helper()
	return harness.Rows[string](t, `select r.user_id || ' ' || n.title from notification_receipt r
		join notification n on n.id = r.notification_id where `+where+`
		order by r.user_id collate "C", n.title collate "C"`, args...)
}

// count is the number of rows of table that match where.
func count(t *testing.T, table, where string, args ...any) int {
	t.Helper()
	return harness.One[int](t, `select count(*)::int from `+table+` where `+where, args...)
}

// boxTitles reads every page of a box of p and returns the titles of its events, in order.
func (f *suite) boxTitles(t *testing.T, p person, box string) []string {
	t.Helper()
	var titles []string
	for _, n := range harness.Paged[notification](t, f.s, p.cred, route+"?limit=100&box="+box) {
		if n.Type != "event" {
			continue
		}
		titles = append(titles, n.Title)
	}
	return titles
}
