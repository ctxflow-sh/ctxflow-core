//go:build integration

// Package notifications tests the notification centre over the session API: the list, the summary and the per-user
// state, with the span quota of the organization as the condition that raises a notification.
package notifications

import (
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

const route = "/api/v1/notifications"

// The quota of the server under test: a warning at 80 percent of it (8 spans), the hard cap at twice it.
const (
	quota   = 10
	warnAt  = 8
	hardCap = 20
)

// The kinds of the span quota.
const (
	kindWarn = "quota.warn"
	kindOver = "quota.over"
	kindCap  = "quota.cap"
)

// notification is the notification object of the contract.
type notification struct {
	Ref            string   `json:"ref"`
	Kind           string   `json:"kind"`
	Type           string   `json:"type"`
	Severity       string   `json:"severity"`
	Blocking       bool     `json:"blocking"`
	Scope          string   `json:"scope"`
	OrganizationID *string  `json:"organizationId"`
	ProjectID      *string  `json:"projectId"`
	EnvironmentID  *string  `json:"environmentId"`
	Title          string   `json:"title"`
	Body           string   `json:"body"`
	Actions        []action `json:"actions"`
	Occurrences    int      `json:"occurrences"`
	CreatedAt      string   `json:"createdAt"`
	LastAt         string   `json:"lastAt"`
	ExpiresAt      *string  `json:"expiresAt"`
	ResolvedAt     *string  `json:"resolvedAt"`
	Read           bool     `json:"read"`
	Archived       bool     `json:"archived"`
}

// action is one button of a notification.
type action struct {
	Label string `json:"label"`
	Href  string `json:"href"`
}

// assertPathAction checks that n has one action, with a label and a path of the web app, which it returns.
func assertPathAction(t *testing.T, n notification) string {
	t.Helper()
	a := harness.Only(t, n.Actions, "actions of "+n.Kind)
	if a.Label == "" || !strings.HasPrefix(a.Href, "/") {
		t.Errorf("action %+v of %s has no label or no path of the web app", a, n.Kind)
	}
	return a.Href
}

// summary is the body of GET /notifications/summary.
type summary struct {
	Unread   int           `json:"unread"`
	Critical int           `json:"critical"`
	Banner   *notification `json:"banner"`
	More     int           `json:"more"`
}

// readAll is the body of POST /notifications/read-all.
type readAll struct {
	Updated int `json:"updated"`
}

type suite struct {
	s *harness.Server
	w *harness.World
}

// person is a signed-in member of an organization.
type person struct {
	tenant harness.Tenant
	id     string
	cred   harness.Credential
}

func newSuite(t *testing.T, opts ...harness.ServerOption) *suite {
	t.Helper()
	s := harness.StartServer(t, append([]harness.ServerOption{harness.WithEnvMap(map[string]string{
		"CTXFLOW_LIMITS_SPANS_PER_MONTH":       "10",
		"CTXFLOW_LIMITS_SPANS_HARD_CAP_FACTOR": "2",
	})}, opts...)...)
	return &suite{s: s, w: harness.SeedWorld(t, s)}
}

// member seeds one more member of the organization of tenant.
func member(t *testing.T, tenant harness.Tenant, role harness.Role) person {
	t.Helper()
	m := harness.SeedMember(t, tenant, harness.MemberOpts{Role: role})
	return person{tenant: tenant, id: m.UserID, cred: harness.Credential{Cookie: m.Cookie}}
}

// worldMember is the member of org with role.
func worldMember(org harness.WorldOrg, role harness.Role) person {
	return person{tenant: org.Tenant, id: org.UserIDs[role], cred: harness.Credential{Cookie: org.Cookies[role]}}
}

// fill ingests spans until the month of the organization of p holds total of them, and checks the usage it reads.
func (f *suite) fill(t *testing.T, p person, total int) {
	t.Helper()
	have := f.usage(t, p).Spans
	var spans []harness.OTLPSpan
	for i := have + 1; i <= total; i++ {
		spans = append(spans, harness.WireSpan(harness.WireSpanOptions{TraceID: harness.TraceOf(i), SpanID: harness.SpanOf(i)}))
	}
	harness.IngestSpans(t, f.s, p.tenant, spans...)
	got := f.usage(t, p)
	harness.Equal(t, "usage", [4]int{got.Spans, got.Quota, got.WarnAt, got.HardCap}, [4]int{total, quota, warnAt, hardCap})
}

// usage is what the quota states are computed from.
type usage struct {
	Spans   int `json:"spans"`
	Quota   int `json:"quota"`
	WarnAt  int `json:"warnAt"`
	HardCap int `json:"hardCap"`
}

func (f *suite) usage(t *testing.T, p person) usage {
	t.Helper()
	return harness.OK[usage](t, harness.Get(t, f.s, p.cred, "/api/v1/usage"))
}

// stable drops the display texts of n, whose figures may change while the notification stays the same, so that two
// reads compare by what the contract keeps; the title must be there all the same.
func stable(t *testing.T, n notification) notification {
	t.Helper()
	if n.Title == "" {
		t.Errorf("notification %s has no title", n.Kind)
	}
	n.Title, n.Body = "", ""
	return n
}

// list reads one page of the notifications of p; query is empty or starts with "?".
func (f *suite) list(t *testing.T, p person, query string) []notification {
	t.Helper()
	page := harness.OKExact[harness.Page[notification]](t, harness.Get(t, f.s, p.cred, route+query))
	harness.Equal(t, "nextCursor of "+query, page.NextCursor, nil)
	for i := range page.Items {
		page.Items[i] = stable(t, page.Items[i])
	}
	return page.Items
}

// only is the single notification of a box of p.
func (f *suite) only(t *testing.T, p person, box string) notification {
	t.Helper()
	return harness.Only(t, f.list(t, p, "?box="+box), box+" notifications")
}

func (f *suite) summary(t *testing.T, p person) summary {
	t.Helper()
	got := harness.OKExact[summary](t, harness.Get(t, f.s, p.cred, route+"/summary"))
	if got.Banner != nil {
		*got.Banner = stable(t, *got.Banner)
	}
	return got
}

// itemRoute is the path of the notification ref.
func itemRoute(ref string) string { return route + "/" + url.PathEscape(ref) }

// patch changes the state of a notification and returns the answer, which must be 200.
func (f *suite) patch(t *testing.T, p person, ref string, body map[string]any) notification {
	t.Helper()
	return stable(t, harness.OKExact[notification](t, harness.API(t, f.s, p.cred, http.MethodPatch, itemRoute(ref), body)))
}

// markAllRead calls read-all as p and returns how many changed.
func (f *suite) markAllRead(t *testing.T, p person) int {
	t.Helper()
	return harness.OKExact[readAll](t, harness.API(t, f.s, p.cred, http.MethodPost, route+"/read-all", nil)).Updated
}

// stateOf is what the database holds about the user, apart from the sessions, which a request may renew.
func stateOf(t *testing.T, p person) map[string][]string {
	t.Helper()
	return harness.RowsMentioning(t, p.id, "session")
}

// persists runs a change of actor and checks its side effects: rows of the actor changed; the rows of bystander and of
// an organization of the world that is not the actor's did not; and no table of the actor's organization changed that
// holds no row of the actor.
func (f *suite) persists(t *testing.T, actor, bystander person, change func()) {
	t.Helper()
	actorBefore, bystanderBefore := stateOf(t, actor), stateOf(t, bystander)
	orgBefore := harness.SnapshotTenant(t, actor.tenant.TenantID)
	other := f.w.B.Tenant.TenantID
	if other == actor.tenant.TenantID {
		other = f.w.A.Tenant.TenantID
	}
	otherBefore := harness.SnapshotTenant(t, other)
	change()
	actorAfter := stateOf(t, actor)
	if reflect.DeepEqual(actorBefore, actorAfter) {
		t.Error("the change persisted nothing for the user")
	}
	harness.Equal(t, "rows of another member", stateOf(t, bystander), bystanderBefore)
	harness.AssertUnchanged(t, other, otherBefore)
	for _, table := range harness.ChangedTables(orgBefore, harness.SnapshotTenant(t, actor.tenant.TenantID)) {
		if actorBefore[table] == nil && actorAfter[table] == nil {
			t.Errorf("table %s of the organization changed and holds no row of the user", table)
		}
	}
}

// changes patches the notification of want as actor and checks the answer and the side effects (see persists).
func (f *suite) changes(t *testing.T, actor, bystander person, body map[string]any, want notification) {
	t.Helper()
	f.persists(t, actor, bystander, func() {
		harness.Equal(t, "answer", f.patch(t, actor, want.Ref, body), want)
	})
}

// assertQuota checks the fields of a quota notification of tenant that do not depend on the user.
func assertQuota(t *testing.T, got notification, tenant harness.Tenant, kind, severity string, blocking bool) {
	t.Helper()
	harness.Equal(t, "kind, type, severity, blocking",
		[4]any{got.Kind, got.Type, got.Severity, got.Blocking}, [4]any{kind, "condition", severity, blocking})
	harness.Equal(t, "scope", got.Scope, "organization")
	harness.Equal(t, "organizationId", harness.Deref(t, got.OrganizationID, "organizationId"), tenant.TenantID)
	harness.Equal(t, "projectId, environmentId", [2]*string{got.ProjectID, got.EnvironmentID}, [2]*string{})
	harness.Equal(t, "occurrences", got.Occurrences, 1)
	harness.Equal(t, "expiresAt of a condition", got.ExpiresAt, nil)
	if got.Ref == "" || len(got.Ref) > 512 {
		t.Errorf("ref %q is not 1 to 512 characters", got.Ref)
	}
	now := time.Now().UTC()
	month := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	harness.AssertTimeText(t, "createdAt is the start of the month", got.CreatedAt, month)
	harness.AssertTimeText(t, "lastAt is the start of the month", got.LastAt, month)
}

// with is n with the given per-user state: what the same notification looks like after a change.
func with(n notification, read, archived bool) notification {
	n.Read, n.Archived = read, archived
	return n
}
