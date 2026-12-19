//go:build integration

package erasure

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// Trace numbers of the lifecycle case: the trace of the user (a child span arrives first, then the root that names the
// user), the trace of the other user and the trace the user sends while the request is pending.
const (
	userTrace  = 1
	otherTrace = 2
	lateTrace  = 3
)

// lifecycleRow is a row of end_user_erasure.
type lifecycleRow struct {
	Status      string         `db:"status"`
	UserRef     *string        `db:"user_ref"`
	RequestedBy *string        `db:"requested_by"`
	RequestedAt time.Time      `db:"requested_at"`
	CancelledBy *string        `db:"cancelled_by"`
	CancelledAt *time.Time     `db:"cancelled_at"`
	DoneAt      *time.Time     `db:"done_at"`
	Counts      map[string]any `db:"counts"`
}

const lifecycleColumns = `status, user_ref, requested_by, requested_at, cancelled_by, cancelled_at, done_at, counts`

// ledgerRow is a row of the ledger of a trace.
type ledgerRow struct {
	Seq         string  `db:"seq"`
	Hash        string  `db:"hash"`
	PrevHash    *string `db:"prev_hash"`
	ContentHash string  `db:"content_hash"`
}

// erasureAudit is a row of the end-user audit.
type erasureAudit struct {
	RequestedBy *string        `db:"requested_by"`
	RequestedAt time.Time      `db:"requested_at"`
	RowCounts   map[string]any `db:"row_counts"`
	Complete    bool           `db:"complete"`
	PurgedAt    *time.Time     `db:"purged_at"`
}

const erasureAuditColumns = `requested_by, requested_at, row_counts, complete, purged_at`

// lifecycle is the walk of one erasure on organization A of the world, with what the early stages leave for the late ones.
type lifecycle struct {
	*eraseSuite
	tenant      harness.Tenant
	owner       harness.Credential
	ownerID     string
	user, other string
	// before the erase: the ledger of the user's trace, its text rows, the spans of the other trace, the lookup rows and
	// the end-user audit rows
	ledger                               []ledgerRow
	text, otherSpans, lookup, auditCount int
	// after the erase: the answer, the request row and the sequence numbers of the ledger rows of the traces of the user
	result    erasureResult
	request   lifecycleRow
	requested time.Time
	seqs      []int
	// after the sweep: the tombstones of those rows
	tombs []tombstone
}

func (l *lifecycle) body(trace int, specs ...traceSpan) map[string]any {
	return l.traceBody("erase-lifecycle", "it.erasure.lifecycle", trace, specs...)
}

// endUsers is a call of the erasure routes of organization A as its owner.
func (l *lifecycle) endUsers(t *testing.T, action string) harness.Resp {
	t.Helper()
	return l.act(t, l.owner, l.tenant.ProjectID, action, l.user)
}

func (l *lifecycle) search(t *testing.T) erasureSearch {
	t.Helper()
	return harness.OKExact[erasureSearch](t, l.endUsers(t, "search"))
}

func (l *lifecycle) list(t *testing.T) erasureList {
	t.Helper()
	return harness.OKExact[erasureList](t, harness.Get(t, l.s, l.owner, endUsersPath(l.tenant.ProjectID)+"/erasures"))
}

// requestRows reads the requests of the user.
func (l *lifecycle) requestRows(t *testing.T, where string, args ...any) []lifecycleRow {
	t.Helper()
	return harness.Rows[lifecycleRow](t, `select `+lifecycleColumns+` from end_user_erasure where tenant_id = $1 and `+where,
		append([]any{l.tenant.TenantID}, args...)...)
}

func ledgerOf(t *testing.T, environmentID, trace string) []ledgerRow {
	t.Helper()
	return harness.Rows[ledgerRow](t, `select seq::text as seq, hash, prev_hash, content_hash from evidence_event
		where environment_id = $1 and trace_id = $2 order by seq`, environmentID, trace)
}

// rows counts the rows of a table of the environment of the organization that belong to a trace.
func (l *lifecycle) rows(t *testing.T, table string, trace int) int {
	t.Helper()
	return traceRows(t, table, l.tenant.EnvironmentID, harness.TraceOf(trace))
}

// auditRows reads the end-user audit rows of an event.
func (l *lifecycle) auditRows(t *testing.T, event string) []erasureAudit {
	t.Helper()
	return harness.Rows[erasureAudit](t, `select `+erasureAuditColumns+` from purge_audit
		where tenant_id = $1 and scope = 'end_user' and event = $2 order by requested_at desc`, l.tenant.TenantID, event)
}

func (f *eraseSuite) lifecycleWalk(t *testing.T) {
	a := f.w.A
	l := &lifecycle{
		eraseSuite: f, tenant: a.Tenant, owner: a.As(harness.RoleOwner), ownerID: a.UserIDs[harness.RoleOwner],
		user: f.user("lc-user"), other: f.user("lc-other"),
	}
	l.ingestAndSearch(t)
	l.erase(t)
	l.readBackWhilePending(t)
	l.lateSpans(t)
	l.exportWhilePending(t)
	l.cancel(t)
	l.cancelFailures(t)
	l.sweep(t)
	l.readBackAfterSweep(t)
}

// ingestAndSearch ingests the traces (the child span arrives BEFORE the span that names the user), checks the lookup and
// takes the reference of what the erase must leave alone.
func (l *lifecycle) ingestAndSearch(t *testing.T) {
	key := l.w.A.IngestKey
	l.ingest(t, key,
		l.body(userTrace, traceSpan{n: 2, parent: 1, attrs: []harness.KeyValue{harness.Attribute("peer.service", "vendor")}}),
		l.body(userTrace, traceSpan{n: 1, attrs: agentAttributes(l.user, "lc-conv")}),
		l.body(otherTrace, traceSpan{n: 1, attrs: agentAttributes(l.other, "lc-conv-other")}))
	harness.AssertHas(t, "traces", l.traces(t, l.owner, l.tenant), harness.TraceOf(userTrace), harness.TraceOf(otherTrace))

	// E1 search: the traces the erasure would take, with the user's own counts.
	found := l.search(t)
	harness.Equal(t, "user", found.UserID, l.user)
	harness.Equal(t, "rows", found.Rows, []erasureRow{{Environment: "prod", Traces: 1, Spans: 2, Conversations: 1, Turns: 1}})
	if found.Pending != nil {
		t.Errorf("pending %+v, want none", found.Pending)
	}

	// Reference: the ledger and text of the trace, and the other user's rows.
	l.ledger = ledgerOf(t, l.tenant.EnvironmentID, harness.TraceOf(userTrace))
	if len(l.ledger) != 2 {
		t.Fatalf("%d ledger rows of the trace, want 2", len(l.ledger))
	}
	l.text = l.rows(t, "span_text", userTrace)
	if l.text == 0 {
		t.Fatal("the trace has no text rows")
	}
	l.otherSpans = l.rows(t, "span", otherTrace)
	l.lookup = harness.Count(t, `select count(*)::int from end_user_trace where tenant_id = $1`, l.tenant.TenantID)
	l.auditCount = harness.Count(t, `select count(*)::int from purge_audit where tenant_id = $1 and scope = 'end_user'`, l.tenant.TenantID)
}

// erase checks E2: the response, the side effects (the request row, the audit, what stays) and the lists that show it.
func (l *lifecycle) erase(t *testing.T) {
	l.result = harness.OK[erasureResult](t, l.endUsers(t, "erase"))
	harness.Equal(t, "result", [3]any{l.result.UserID, l.result.Status, l.result.Environments}, [3]any{l.user, "pending", 1})
	// The request row, with eraseAt = requested_at + 7 days.
	l.request = harness.First(t, l.requestRows(t, `user_ref = $2`, l.user), "request rows")
	l.requested = l.request.RequestedAt
	harness.Equal(t, "request", [4]any{l.request.Status, deref(l.request.UserRef), deref(l.request.RequestedBy), l.request.CancelledBy},
		[4]any{"pending", l.user, l.ownerID, (*string)(nil)})
	if l.request.CancelledAt != nil || l.request.DoneAt != nil {
		t.Errorf("request %+v is cancelled or done", l.request)
	}
	harness.AssertJSONMatches(t, "counts of the request", l.request.Counts, `{"traces": 1, "spans": 2}`)
	harness.AssertTimeText(t, "eraseAt", harness.Deref(t, l.result.EraseAt, "eraseAt"), l.requested.Add(graceDays*24*time.Hour))
	harness.Equal(t, "trace rows of the request", harness.Count(t, `select count(*)::int from end_user_erasure_trace
		where tenant_id = $1 and environment_id = $2 and trace_id = $3`, l.tenant.TenantID, l.tenant.EnvironmentID, harness.TraceOf(userTrace)), 1)
	l.assertRequestedAudit(t)
	// Only span rows go; the ledger, text and lookup stay; the other user's trace stays.
	harness.Equal(t, "span rows of the trace", l.rows(t, "span", userTrace), 0)
	harness.Equal(t, "ledger of the trace", ledgerOf(t, l.tenant.EnvironmentID, harness.TraceOf(userTrace)), l.ledger)
	harness.Equal(t, "text rows of the trace", l.rows(t, "span_text", userTrace), l.text)
	harness.Equal(t, "lookup rows", harness.Count(t, `select count(*)::int from end_user_trace where tenant_id = $1`, l.tenant.TenantID), l.lookup)
	harness.Equal(t, "span rows of the other trace", l.rows(t, "span", otherTrace), l.otherSpans)
}

// deref is *p, or "" when p is nil, for a comparison where a nil is a mismatch anyway.
func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// assertRequestedAudit checks the audit row of the request: counts and who asked, and no user.
func (l *lifecycle) assertRequestedAudit(t *testing.T) {
	audit := harness.First(t, l.auditRows(t, "requested"), "requested audit rows")
	harness.Equal(t, "requested_by", deref(audit.RequestedBy), l.ownerID)
	harness.AssertJSONMatches(t, "row_counts", audit.RowCounts, `{"traces": 1, "spans": 2}`)
	if audit.Complete || audit.PurgedAt != nil {
		t.Errorf("audit %+v is complete or purged", audit)
	}
	if strings.Contains(harness.JSON(t, audit), l.user) {
		t.Error("the audit row names the user")
	}
	harness.Equal(t, "end-user audit rows", harness.Count(t,
		`select count(*)::int from purge_audit where tenant_id = $1 and scope = 'end_user'`, l.tenant.TenantID), l.auditCount+1)
}

// readBackWhilePending checks that the lists and the reads hide the whole trace at once, and that a second request is
// a 409 CONFLICT that changes nothing.
func (l *lifecycle) readBackWhilePending(t *testing.T) {
	eraseAt := harness.Deref(t, l.result.EraseAt, "eraseAt")
	item := harness.Find(t, l.list(t).Erasures, "the request in the list", func(e erasureItem) bool { return e.UserID == l.user })
	harness.Equal(t, "listed request", item, erasureItem{UserID: l.user, RequestedBy: new("it"), RequestedAt: harness.ISOText(l.requested), EraseAt: eraseAt})
	pending := l.search(t)
	harness.Equal(t, "pending", pending.Pending, &erasurePending{UserID: l.user, EraseAt: eraseAt})
	harness.Equal(t, "rows", pending.Rows, []erasureRow{{Environment: "prod", Traces: 1}})
	if len(pending.Shared.Users) != 0 || pending.Shared.UsersMore != 0 || pending.Shared.UnresolvedTurns != 0 {
		t.Errorf("shared %+v, want nobody", pending.Shared)
	}
	traces := l.traces(t, l.owner, l.tenant)
	harness.AssertLacks(t, "traces", traces, harness.TraceOf(userTrace))
	harness.AssertHas(t, "traces", traces, harness.TraceOf(otherTrace))
	harness.AssertLacks(t, "span traces", l.spanTraces(t, l.owner, l.tenant), harness.TraceOf(userTrace))
	principals := l.principals(t, l.owner, l.tenant)
	harness.AssertLacks(t, "conversations", principals, l.user)
	harness.AssertHas(t, "conversations", principals, l.other)

	// E2 errors: a second request is a 409 CONFLICT and changes nothing.
	before := harness.SnapshotTenant(t, l.tenant.TenantID)
	harness.AssertDefined(t, l.endUsers(t, "erase"), http.StatusConflict, "CONFLICT")
	harness.AssertUnchanged(t, l.tenant.TenantID, before)
}

// lateSpans checks E5: a new span of the pending trace, and a new trace of the user, are in the ledger and hidden.
func (l *lifecycle) lateSpans(t *testing.T) {
	ledgerCount := l.rows(t, "evidence_event", userTrace)
	key := l.w.A.IngestKey
	l.ingest(t, key, l.body(userTrace, traceSpan{n: 3, parent: 1, attrs: []harness.KeyValue{harness.Attribute("input.value", "late text")}}))
	l.ingest(t, key, l.body(lateTrace, traceSpan{n: 1, attrs: agentAttributes(l.user, "lc-conv")}))
	harness.Equal(t, "ledger rows of the trace", l.rows(t, "evidence_event", userTrace), ledgerCount+1)
	harness.Equal(t, "ledger rows of the late trace", l.rows(t, "evidence_event", lateTrace), 1)
	harness.Equal(t, "span rows of the trace", l.rows(t, "span", userTrace), 0)
	harness.Equal(t, "span rows of the late trace", l.rows(t, "span", lateTrace), 0)
	if l.rows(t, "span_text", userTrace) <= l.text {
		t.Error("the text of the late span was not stored")
	}
	harness.Equal(t, "request trace rows", harness.Count(t, `select count(*)::int from end_user_erasure_trace where tenant_id = $1 and trace_id = any($2)`,
		l.tenant.TenantID, []string{harness.TraceOf(userTrace), harness.TraceOf(lateTrace)}), 2)
	late := l.search(t)
	harness.Equal(t, "rows", late.Rows, []erasureRow{{Environment: "prod", Traces: 2}})
	harness.AssertLacks(t, "traces", l.traces(t, l.owner, l.tenant), harness.TraceOf(lateTrace))
	harness.AssertLacks(t, "span traces", l.spanTraces(t, l.owner, l.tenant), harness.TraceOf(userTrace))
}

// exportWhilePending checks that the export shows the ledger rows of both traces as tombstones and leaves their text out.
func (l *lifecycle) exportWhilePending(t *testing.T) {
	lines := harness.ExportLines(t, l.s, l.owner, l.tenant.ProjectID)
	l.seqs = harness.Rows[int](t, `select seq::int from evidence_event where environment_id = $1 and trace_id = any($2) order by seq`,
		l.tenant.EnvironmentID, []string{harness.TraceOf(userTrace), harness.TraceOf(lateTrace)})
	if len(l.seqs) != 4 {
		t.Fatalf("%d ledger rows of the two traces, want 4", len(l.seqs))
	}
	events := l.eventsOf(lines, false)
	if len(events) != 4 {
		t.Fatalf("%d tombstones in the export, want 4", len(events))
	}
	for _, e := range events {
		if e.TraceID != nil || e.SpanID != nil || e.EventTime != nil {
			t.Errorf("seq %d keeps %v %v %v", e.Seq, e.TraceID, e.SpanID, e.EventTime)
		}
		harness.Equal(t, "payload", harness.JSONValue(t, e.Payload), any(map[string]any{"redacted": true}))
		// While pending, redacted_at is the time of the request.
		harness.AssertTimeText(t, "redacted_at", harness.Deref(t, e.RedactedAt, "redacted_at"), l.requested)
	}
	texts := harness.Select(lines, func(e harness.ExportLine) bool { return e.Type == "text" })
	mentions := func(user string) bool {
		return slices.ContainsFunc(texts, func(e harness.ExportLine) bool {
			return e.Value != nil && strings.Contains(*e.Value, "private text of "+user)
		})
	}
	if mentions(l.user) {
		t.Error("the export holds the text of the user")
	}
	if !mentions(l.other) {
		t.Error("the export lost the text of the other user")
	}
}

// eventsOf lists the event lines of the environment of the organization for the ledger rows of the user's traces; with
// redactedOnly, only the ones that carry redacted_at.
func (l *lifecycle) eventsOf(lines []harness.ExportLine, redactedOnly bool) []harness.ExportLine {
	return harness.Select(lines, func(e harness.ExportLine) bool {
		return e.Type == "event" && e.EnvironmentID == l.tenant.EnvironmentID && slices.Contains(l.seqs, e.Seq) && (!redactedOnly || e.RedactedAt != nil)
	})
}

// cancel checks E3: the response, the side effects (the request closed, the audit, the spans projected again) and the
// read back.
func (l *lifecycle) cancel(t *testing.T) {
	cancelled := harness.OKExact[erasureResult](t, l.endUsers(t, "erase/cancel"))
	harness.Equal(t, "result", cancelled, erasureResult{UserID: l.user, Status: "cancelled", Environments: 1})
	row := harness.First(t, harness.Rows[lifecycleRow](t, `select `+lifecycleColumns+` from end_user_erasure where id = (
		select id from end_user_erasure where tenant_id = $1 and status = 'cancelled' order by cancelled_at desc limit 1)`, l.tenant.TenantID), "cancelled request")
	harness.Equal(t, "request", [3]any{row.Status, row.UserRef, deref(row.CancelledBy)}, [3]any{"cancelled", (*string)(nil), l.ownerID})
	harness.Deref(t, row.CancelledAt, "cancelled_at")
	harness.Equal(t, "request trace rows", harness.Count(t, `select count(*)::int from end_user_erasure_trace where tenant_id = $1 and trace_id = any($2)`,
		l.tenant.TenantID, []string{harness.TraceOf(userTrace), harness.TraceOf(lateTrace)}), 0)
	audit := harness.First(t, l.auditRows(t, "cancelled"), "cancelled audit rows")
	harness.Equal(t, "requested_by", deref(audit.RequestedBy), l.ownerID)
	harness.AssertJSONMatches(t, "row_counts", audit.RowCounts, `{}`)
	if strings.Contains(harness.JSON(t, audit), l.user) {
		t.Error("the cancel audit row names the user")
	}
	// The spans of both traces are projected again from the ledger (3 spans in the first, 1 in the late one).
	harness.Equal(t, "span rows of the trace", l.rows(t, "span", userTrace), 3)
	harness.Equal(t, "span rows of the late trace", l.rows(t, "span", lateTrace), 1)
	if l.rows(t, "span_text", userTrace) <= l.text {
		t.Error("the text of the late span is gone")
	}
	// Read back.
	harness.AssertLacks(t, "pending erasures", harness.Pluck(l.list(t).Erasures, func(e erasureItem) string { return e.UserID }), l.user)
	searched := l.search(t)
	if searched.Pending != nil {
		t.Errorf("pending %+v, want none", searched.Pending)
	}
	harness.Equal(t, "rows", searched.Rows, []erasureRow{{Environment: "prod", Traces: 2, Spans: 4, Conversations: 1, Turns: 2}})
	harness.AssertHas(t, "traces", l.traces(t, l.owner, l.tenant), harness.TraceOf(userTrace), harness.TraceOf(lateTrace), harness.TraceOf(otherTrace))
	harness.AssertHas(t, "conversations", l.principals(t, l.owner, l.tenant), l.user)
}

// cancelFailures checks that nothing pending is a 404 and that a cancel after the grace period is a 409, and that
// neither changes anything.
func (l *lifecycle) cancelFailures(t *testing.T) {
	// E3 error: nothing is pending any more.
	before := harness.SnapshotTenant(t, l.tenant.TenantID)
	harness.AssertDefined(t, l.endUsers(t, "erase/cancel"), http.StatusNotFound, "NOT_FOUND")
	harness.AssertUnchanged(t, l.tenant.TenantID, before)

	// Erase again, let the grace period pass: cancelling is now a 409 and changes nothing.
	l.endUsers(t, "erase").RequireStatus(t, http.StatusOK)
	ageErasures(t, l.tenant.TenantID, l.user)
	l.request = harness.First(t, l.requestRows(t, `status = 'pending' and user_ref = $2`, l.user), "second request")
	beforeLate := harness.SnapshotTenant(t, l.tenant.TenantID)
	harness.AssertDefined(t, l.endUsers(t, "erase/cancel"), http.StatusConflict, "CONFLICT")
	harness.AssertUnchanged(t, l.tenant.TenantID, beforeLate)
}

// sweepResult is the answer of the purge sweep: the counts of its erasure pass.
type sweepResult struct {
	Erasures map[string]int `json:"erasures"`
}

// ledgerState is a row of the ledger as the chain sees it.
type ledgerState struct {
	Seq         int       `db:"seq"`
	Hash        string    `db:"hash"`
	PrevHash    *string   `db:"prev_hash"`
	ContentHash string    `db:"content_hash"`
	ReceivedAt  time.Time `db:"received_at"`
}

// tombstone is a ledger row of an erased trace.
type tombstone struct {
	ledgerState
	TraceID    *string         `db:"trace_id"`
	SpanID     *string         `db:"span_id"`
	EventTime  *time.Time      `db:"event_time"`
	Payload    json.RawMessage `db:"payload"`
	RedactedAt *time.Time      `db:"redacted_at"`
	Kind       string          `db:"kind"`
}

// sweep checks E6: the tombstones, the text and spans gone, the audit and the closed request.
func (l *lifecycle) sweep(t *testing.T) {
	env := l.tenant.EnvironmentID
	traces := []string{harness.TraceOf(userTrace), harness.TraceOf(lateTrace)}
	spanEvents := harness.Count(t, `select count(*)::int from evidence_event where environment_id = $1 and kind = 'span' and trace_id = any($2)`, env, traces)
	textCount := harness.Count(t, `select count(*)::int from span_text where environment_id = $1 and trace_id = any($2)`, env, traces)
	head := harness.HeadOf(t, l.tenant)
	pre := harness.Rows[ledgerState](t, `select seq::int as seq, hash, prev_hash, content_hash, received_at from evidence_event
		where environment_id = $1 and seq::int = any($2) order by seq`, env, l.seqs)
	if len(pre) != 4 {
		t.Fatalf("%d ledger rows before the sweep, want 4", len(pre))
	}
	lookupOther := harness.Count(t, `select count(*)::int from end_user_trace where tenant_id = $1 and user_ref = $2`, l.tenant.TenantID, l.other)
	if lookupOther == 0 {
		t.Fatal("the lookup has no rows of the other user")
	}
	sweepStart := time.Now().Add(-2 * time.Second)
	// The test route runs the task twice and answers with the result of the last run, so the counts of the run that did the
	// work are not observable: assert the shape and `failed`; the counts are asserted from the database below.
	swept := harness.RunTask[sweepResult](t, l.s, harness.TaskPurgeSweep)
	for _, name := range []string{"due", "steps", "rows", "finished", "failed"} {
		if _, ok := swept.Erasures[name]; !ok {
			t.Errorf("the sweep result has no erasures.%s: %v", name, swept.Erasures)
		}
	}
	harness.Equal(t, "failed", swept.Erasures["failed"], 0)
	harness.RunTaskUntil(t, l.s, harness.TaskPurgeSweep, func() bool { return erasuresDone(t, l.tenant.TenantID) == 1 }, 0)

	counts := fmt.Sprintf(`{"traces": 2, "spans": %d, "text": %d}`, spanEvents, textCount)
	done := harness.First(t, l.requestRows(t, `status = 'done'`), "closed request")
	harness.Equal(t, "request", [2]any{done.Status, done.UserRef}, [2]any{"done", (*string)(nil)})
	harness.AssertJSONMatches(t, "counts", done.Counts, counts)
	doneAt := harness.Deref(t, done.DoneAt, "done_at")
	purged := harness.First(t, l.auditRows(t, "purged"), "purged audit rows")
	harness.Equal(t, "requested_by", deref(purged.RequestedBy), l.ownerID)
	harness.AssertJSONMatches(t, "row_counts", purged.RowCounts, counts)
	harness.Deref(t, purged.PurgedAt, "purged_at")
	if !purged.Complete {
		t.Error("the purged audit row is not complete")
	}
	// The audit copies the time of the request, not the time of the sweep.
	if !purged.RequestedAt.Equal(l.request.RequestedAt) {
		t.Errorf("audit requested_at %v, want the time of the request %v", purged.RequestedAt, l.request.RequestedAt)
	}
	harness.Equal(t, "request trace rows", harness.Count(t, `select count(*)::int from end_user_erasure_trace where tenant_id = $1`, l.tenant.TenantID), 0)
	harness.Equal(t, "lookup rows of the other user", harness.Count(t,
		`select count(*)::int from end_user_trace where tenant_id = $1 and user_ref = $2`, l.tenant.TenantID, l.other), lookupOther)
	for _, trace := range []int{userTrace, lateTrace} {
		harness.Equal(t, "span rows", l.rows(t, "span", trace), 0)
		harness.Equal(t, "text rows", l.rows(t, "span_text", trace), 0)
	}
	l.assertTombstones(t, pre, sweepStart, doneAt)
	harness.Equal(t, "chain head", harness.HeadOf(t, l.tenant), head)
	harness.Equal(t, "span rows of the other trace", l.rows(t, "span", otherTrace), l.otherSpans)
	harness.Equal(t, "ledger rows of the other trace", l.rows(t, "evidence_event", otherTrace), 1)
	harness.Equal(t, "lookup rows of the user", harness.Count(t, `select count(*)::int from end_user_trace where tenant_id = $1 and user_ref = $2`, l.tenant.TenantID, l.user), 0)
}

// assertTombstones checks every tombstone, the late span included: identity fields gone, chain fields unchanged,
// redacted_at the time of the erase (between the start of the sweep and the closing of the request).
func (l *lifecycle) assertTombstones(t *testing.T, pre []ledgerState, sweepStart, doneAt time.Time) {
	tombs := harness.Rows[tombstone](t, `select seq::int as seq, hash, prev_hash, content_hash, received_at, trace_id, span_id, event_time,
		payload, redacted_at, kind from evidence_event where environment_id = $1 and redacted_at is not null and seq::int = any($2) order by seq`,
		l.tenant.EnvironmentID, l.seqs)
	if len(tombs) != 4 {
		t.Fatalf("%d tombstones, want 4", len(tombs))
	}
	for i, tomb := range tombs {
		if tomb.TraceID != nil || tomb.SpanID != nil || tomb.EventTime != nil || tomb.Kind != "span" {
			t.Errorf("tombstone %d: %+v", i, tomb)
		}
		harness.Equal(t, "payload", harness.JSONValue(t, tomb.Payload), any(map[string]any{"redacted": true}))
		got := tomb.ledgerState
		want := pre[i]
		if got.Seq != want.Seq || got.Hash != want.Hash || got.ContentHash != want.ContentHash || !got.ReceivedAt.Equal(want.ReceivedAt) ||
			deref(got.PrevHash) != deref(want.PrevHash) || (got.PrevHash == nil) != (want.PrevHash == nil) {
			t.Errorf("tombstone %d changed a chain field: %+v, was %+v", i, got, want)
		}
		redactedAt := harness.Deref(t, tomb.RedactedAt, "redacted_at")
		if redactedAt.UnixMilli() < sweepStart.UnixMilli() || redactedAt.UnixMilli() > doneAt.UnixMilli() {
			t.Errorf("tombstone %d: redacted_at %v is not between the sweep start %v and %v", i, redactedAt, sweepStart, doneAt)
		}
	}
	l.tombs = tombs
}

// readBackAfterSweep checks that nothing is left for the user, that the chain verifies and that the export keeps the
// tombstones with the time of the erase.
func (l *lifecycle) readBackAfterSweep(t *testing.T) {
	empty := l.search(t)
	if len(empty.Rows) != 0 || empty.Pending != nil {
		t.Errorf("lookup %+v, want no rows and no pending request", empty)
	}
	harness.AssertLacks(t, "pending erasures", harness.Pluck(l.list(t).Erasures, func(e erasureItem) string { return e.UserID }), l.user)
	verify := harness.OK[harness.VerifyBody](t, harness.Get(t, l.s, l.owner, envPath(l.tenant)+"/chain/verify"))
	if !verify.OK {
		t.Errorf("the chain does not verify: %+v", verify)
	}
	body := harness.Get(t, l.s, l.owner, harness.ProjectsPath+"/"+l.tenant.ProjectID+"/export").RequireStatus(t, http.StatusOK).Body
	tombs := l.eventsOf(harness.ParseExportLines(t, string(body)), true)
	if len(tombs) != 4 {
		t.Fatalf("%d tombstones in the export, want 4", len(tombs))
	}
	// After the erase, the export carries the time of the erase.
	for i, line := range tombs {
		harness.AssertTimeText(t, "redacted_at", harness.Deref(t, line.RedactedAt, "redacted_at"), harness.Deref(t, l.tombs[i].RedactedAt, "redacted_at"))
	}
	if strings.Contains(string(body), l.user) {
		t.Error("the export still holds the user")
	}
	traces := l.traces(t, l.owner, l.tenant)
	harness.AssertLacks(t, "traces", traces, harness.TraceOf(userTrace))
	harness.AssertHas(t, "traces", traces, harness.TraceOf(otherTrace))
}
