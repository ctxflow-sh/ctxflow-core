//go:build integration

package erasure

import (
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// erasureRow is a row of the counts of the erasure lookup: what the erasure would take in one environment.
type erasureRow struct {
	Environment                         string
	Traces, Spans, Conversations, Turns int
}

// erasurePending is a pending erasure as the lookup and the list show it.
type erasurePending struct {
	UserID  string `json:"userId"`
	EraseAt string `json:"eraseAt"`
}

// sharedUser is another user of a trace of the erasure lookup.
type sharedUser struct {
	Environment   string
	UserRef       string
	Turns         int
	Conversations []string
}

// erasureShared is what the lookup says about the users who share the traces of the user.
type erasureShared struct {
	Users           []sharedUser
	UsersMore       int
	UnresolvedTurns int
	Partial         bool
}

// erasureSearch is the answer of the erasure lookup.
type erasureSearch struct {
	UserID  string `json:"userId"`
	Rows    []erasureRow
	Shared  erasureShared
	Pending *erasurePending
}

// erasureResult is the answer of an erase or a cancel.
type erasureResult struct {
	UserID       string `json:"userId"`
	Status       string
	Environments int
	EraseAt      *string
}

// erasureItem is a pending erasure of the list of a project.
type erasureItem struct {
	UserID      string `json:"userId"`
	RequestedBy *string
	RequestedAt string
	EraseAt     string
}

// erasureList is the list of the pending erasures of a project.
type erasureList struct{ Erasures []erasureItem }

// traceItem is a trace of the traces read.
type traceItem struct {
	TraceID  string `json:"traceId"`
	TraceRef string `json:"traceRef"`
}

// tracePage is a page of the traces read, with the state of the span rows behind it.
type tracePage struct {
	Items    []traceItem
	Indexing struct{ State string }
}

// eraseSuite is a server, a world and the clock of the end-user erasure cases.
type eraseSuite struct {
	s *harness.Server
	w *harness.World
	// suffix makes the user ids unique, so that a scan of every table for a user cannot hit the data of another case.
	suffix string
	// now is the time of every span: two environments that get the same trace hold the same times.
	now time.Time
}

func startEraseSuite(t *testing.T) *eraseSuite {
	t.Helper()
	s := harness.StartServer(t)
	return &eraseSuite{s: s, w: harness.SeedWorld(t, s), suffix: uuid.NewString()[:8], now: time.Now()}
}

// user is the id of an end user of these cases.
func (f *eraseSuite) user(name string) string { return "erase-" + name + "-" + f.suffix }

// traceSpan is a span of a test trace: n is its number in the trace and parent the number of its parent (0 for a root).
type traceSpan struct {
	n, parent int
	name      string
	kind      int
	attrs     []harness.KeyValue
}

// noAttributes is an attribute list that is sent empty, as the TypeScript requests with `attrs: []`.
var noAttributes = []harness.KeyValue{}

// span builds a span of trace `trace`, dated `trace` seconds before the clock of the suite and 500 ms long.
func (f *eraseSuite) span(trace int, s traceSpan) harness.OTLPSpan {
	at := f.now.Add(-time.Duration(trace) * time.Second).UTC().Format(time.RFC3339)
	parent := ""
	if s.parent != 0 {
		parent = harness.SpanOf(trace*100 + s.parent)
	}
	return harness.WireSpan(harness.WireSpanOptions{
		TraceID: harness.TraceOf(trace), SpanID: harness.SpanOf(trace*100 + s.n), ParentSpanID: parent, Name: s.name, Kind: s.kind,
		Start: harness.Nano(at, 0), End: harness.Nano(at, 500), Status: map[string]any{"code": 1}, Attributes: s.attrs,
	})
}

// traceBody is one request with the spans of trace `trace` under one service: a root is named agent, a child child.
func (f *eraseSuite) traceBody(service, scope string, trace int, specs ...traceSpan) map[string]any {
	spans := make([]harness.OTLPSpan, len(specs))
	for i, s := range specs {
		if s.name == "" {
			s.name = map[bool]string{true: "agent", false: "child"}[s.parent == 0]
		}
		spans[i] = f.span(trace, s)
	}
	return harness.ExportRequest(harness.ExportOptions{
		Resource: []harness.KeyValue{harness.Attribute("service.name", service)}, Scope: map[string]any{"name": scope}, Spans: spans,
	})
}

// agentAttributes are the attributes of an agent root span of user in conversation conv, with an input text.
func agentAttributes(user, conv string) []harness.KeyValue {
	return []harness.KeyValue{
		harness.Attribute("openinference.span.kind", "AGENT"), harness.Attribute("user.id", user),
		harness.Attribute("session.id", conv), harness.Attribute("input.value", "private text of "+user),
	}
}

// ingest posts the requests with the ingest key and requires 200 for each.
func (f *eraseSuite) ingest(t *testing.T, secret string, bodies ...map[string]any) {
	t.Helper()
	for _, body := range bodies {
		harness.IngestOK(t, f.s, secret, body)
	}
}

// endUsersPath is the route group of the end users of a project.
func endUsersPath(projectID string) string {
	return harness.ProjectsPath + "/" + projectID + "/end-users"
}

// envPath is the route of an environment.
func envPath(tenant harness.Tenant) string { return "/api/v1/environments/" + tenant.EnvironmentID }

// act calls search, erase or erase/cancel of a project for a user.
func (f *eraseSuite) act(t *testing.T, cred harness.Credential, projectID, action, userID string) harness.Resp {
	t.Helper()
	return harness.API(t, f.s, cred, http.MethodPost, endUsersPath(projectID)+"/"+action, map[string]any{"userId": userID})
}

// principals lists the principal of each conversation of an environment ("" for a conversation with none).
func (f *eraseSuite) principals(t *testing.T, cred harness.Credential, tenant harness.Tenant) []string {
	t.Helper()
	page := harness.OK[pageOf[struct{ PrincipalRef *string }]](t, harness.Get(t, f.s, cred, envPath(tenant)+"/conversations?"+harness.Window+"&limit=100"))
	return harness.Pluck(page.Items, func(c struct{ PrincipalRef *string }) string {
		if c.PrincipalRef == nil {
			return ""
		}
		return *c.PrincipalRef
	})
}

// traces lists the trace ids the traces read shows, once the span rows have caught up (they catch up on read).
func (f *eraseSuite) traces(t *testing.T, cred harness.Credential, tenant harness.Tenant) []string {
	t.Helper()
	page := harness.Eventually(t, 60*time.Second, func() (tracePage, bool) {
		p := harness.OK[tracePage](t, harness.Get(t, f.s, cred, envPath(tenant)+"/traces?limit=100"))
		return p, p.Indexing.State == "ready"
	})
	return harness.Pluck(page.Items, func(i traceItem) string { return i.TraceID })
}

// spanTraces lists the trace ids of the spans read.
func (f *eraseSuite) spanTraces(t *testing.T, cred harness.Credential, tenant harness.Tenant) []string {
	t.Helper()
	page := harness.OK[pageOf[struct{ TraceID string }]](t, harness.Get(t, f.s, cred, envPath(tenant)+"/spans?limit=100"))
	return harness.Pluck(page.Items, func(i struct{ TraceID string }) string { return i.TraceID })
}

// traceRows counts the rows of a table of the environment that belong to the traces.
func traceRows(t testing.TB, table, environmentID string, traces ...string) int {
	t.Helper()
	return harness.Count(t, "select count(*)::int from "+table+" where environment_id = $1 and trace_id = any($2)", environmentID, traces)
}

// spanTraceCount counts the distinct traces of the traces that still have span rows in the environment.
func spanTraceCount(t testing.TB, environmentID string, traces ...string) int {
	t.Helper()
	return harness.Count(t, `select count(distinct trace_id)::int from span where environment_id = $1 and trace_id = any($2)`, environmentID, traces)
}

// ageErasures moves the request of every pending erasure of the tenant (of a user, when not empty) back by 8 days.
// SQL on purpose: requested_at is the server clock and the app role cannot write it, so the test moves it back to pass
// the 7-day grace period (the API has no way to do it).
func ageErasures(t testing.TB, tenantID, userID string) {
	t.Helper()
	harness.Exec(t, `update end_user_erasure set requested_at = now() - interval '8 days'
		where tenant_id = $1 and status = 'pending' and ($2 = '' or user_ref = $2)`, tenantID, userID)
}

// erasuresDone counts the closed erasure requests of the tenant.
func erasuresDone(t testing.TB, tenantID string) int {
	t.Helper()
	return harness.Count(t, `select count(*)::int from end_user_erasure where tenant_id = $1 and status = 'done'`, tenantID)
}
