//go:build integration

package erasure

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// graceDays is the grace period of an erasure.
const graceDays = 7

// eraseFlow is one organization with the users A and B, the user whose erasure the case walks through.
type eraseFlow struct {
	*eraseSuite
	tenant harness.Tenant
	cred   harness.Credential
	// userA is erased, userB stays; traceA are the traces of userA that the erase hides.
	userA, userB string
	traceA       []string
	result       erasureResult
}

// turnBody is one request: the agent turn of user (OpenInference, with its input text) and, when thirdParty, a span of
// another service in the same trace that carries no user.id.
func (f *eraseSuite) turnBody(trace int, user, session string, thirdParty bool) map[string]any {
	scope := map[string]any{"name": "it.erasure"}
	root := f.span(trace, traceSpan{n: 1, name: "agent", attrs: agentAttributes(user, session)})
	entries := []map[string]any{harness.ResourceSpans(harness.ServiceResource("agent-service"), harness.ScopeSpans(scope, []harness.OTLPSpan{root}))}
	if thirdParty {
		vendor := f.span(trace, traceSpan{n: 2, parent: 1, name: "vendor.call", kind: 3, attrs: []harness.KeyValue{harness.Attribute("peer.service", "vendor")}})
		entries = append(entries, harness.ResourceSpans(harness.ServiceResource("vendor-service"), harness.ScopeSpans(scope, []harness.OTLPSpan{vendor})))
	}
	return harness.ExportOf(entries...)
}

func (f *eraseSuite) hideCancelErase(t *testing.T) {
	tenant, cookie := harness.SeedOwnedTenant(t, "erase")
	fl := &eraseFlow{eraseSuite: f, tenant: tenant, cred: harness.Credential{Cookie: cookie}, userA: f.user("user-a"), userB: f.user("user-b")}
	fl.traceA = []string{harness.TraceOf(1), harness.TraceOf(2)}
	fl.searchBefore(t)
	fl.erase(t)
	fl.otherUserVisible(t)
	fl.signalsFollowTheData(t)
	fl.pendingBlocks(t)
	fl.lateSpansStayHidden(t)
	fl.cancel(t)
	fl.eraseAfterGrace(t)
	fl.tombstones(t)
	fl.leftBehind(t)
	fl.chainAndExport(t)
}

// searchBefore ingests the turns and checks the lookup: counts per environment, by trace (the third-party span counts).
func (fl *eraseFlow) searchBefore(t *testing.T) {
	fl.ingest(t, fl.tenant.Secret, fl.turnBody(1, fl.userA, "conv-a", true), fl.turnBody(2, fl.userA, "conv-a", false),
		fl.turnBody(3, fl.userB, "conv-b", false))
	harness.AssertHas(t, "conversations", fl.principals(t, fl.cred, fl.tenant), fl.userA, fl.userB)
	harness.AssertHas(t, "traces", fl.traces(t, fl.cred, fl.tenant), append(fl.traceA, harness.TraceOf(3))...)

	found := harness.OKExact[erasureSearch](t, fl.act(t, fl.cred, fl.tenant.ProjectID, "search", fl.userA))
	if found.Pending != nil {
		t.Errorf("pending %+v, want none", found.Pending)
	}
	harness.Equal(t, "rows", found.Rows, []erasureRow{{Environment: "prod", Traces: 2, Spans: 3, Conversations: 1, Turns: 2}})
	nobody := harness.OKExact[erasureSearch](t, fl.act(t, fl.cred, fl.tenant.ProjectID, "search", "nobody"))
	harness.Equal(t, "rows of nobody", nobody.Rows, []erasureRow{})
}

// erase checks the request: the response, the request row and its trace rows, and the list that shows it.
func (fl *eraseFlow) erase(t *testing.T) {
	fl.result = harness.OK[erasureResult](t, fl.act(t, fl.cred, fl.tenant.ProjectID, "erase", fl.userA))
	harness.Equal(t, "status", fl.result.Status, "pending")
	eraseAt := harness.Deref(t, fl.result.EraseAt, "eraseAt")
	// eraseAt is the server's requested_at + 7 days; one trace row per hidden trace of the request.
	request := harness.One[struct {
		ID          string    `db:"id"`
		RequestedAt time.Time `db:"requested_at"`
	}](t, `select id, requested_at from end_user_erasure where tenant_id = $1 and user_ref = $2`, fl.tenant.TenantID, fl.userA)
	harness.AssertTimeText(t, "eraseAt", eraseAt, request.RequestedAt.Add(graceDays*24*time.Hour))
	harness.Equal(t, "trace rows of the request", harness.Count(t,
		`select count(*)::int from end_user_erasure_trace where erasure_id = $1 and trace_id = any($2)`, request.ID, fl.traceA), 2)
	// The request is listed with the same eraseAt (read back).
	list := harness.OK[erasureList](t, harness.Get(t, fl.s, fl.cred, endUsersPath(fl.tenant.ProjectID)+"/erasures"))
	harness.Equal(t, "pending erasures", harness.Pluck(list.Erasures, func(e erasureItem) erasurePending {
		return erasurePending{UserID: e.UserID, EraseAt: e.EraseAt}
	}), []erasurePending{{UserID: fl.userA, EraseAt: eraseAt}})
	if !harness.ParseTime(t, eraseAt).After(time.Now().Add(6 * 24 * time.Hour)) {
		t.Errorf("eraseAt %s is not more than 6 days away", eraseAt)
	}
}

// otherUserVisible checks that B is untouched and visible at once: only the spans of the traces of A are gone.
func (fl *eraseFlow) otherUserVisible(t *testing.T) {
	env := fl.tenant.EnvironmentID
	harness.Equal(t, "traces of B", spanTraceCount(t, env, harness.TraceOf(3)), 1)
	harness.Equal(t, "traces of B by user", harness.Count(t,
		`select count(distinct trace_id)::int from span where environment_id = $1 and end_user_ref = $2`, env, fl.userB), 1)
	harness.AssertHas(t, "conversations", fl.principals(t, fl.cred, fl.tenant), fl.userB)
	harness.Equal(t, "traces of A", spanTraceCount(t, env, fl.traceA...), 0)
	harness.Equal(t, "spans of the conversation of A", harness.Count(t,
		`select count(*)::int from span where environment_id = $1 and conversation_key = 'conv-a'`, env), 0)
}

// signal is the presence of a signal of an environment, in a form that can be compared across tenants.
type signal struct {
	Signal              string
	Present             bool
	FirstSeen, LastSeen *string
}

// signalsOf reads the signals that go from the agent turns to the item content hash of an environment.
func (f *eraseSuite) signalsOf(t *testing.T, cred harness.Credential, tenant harness.Tenant) []signal {
	t.Helper()
	body := harness.OK[struct{ Signals []signal }](t, harness.Get(t, f.s, cred, envPath(tenant)+"/capabilities"))
	wanted := []string{"agent-turns", "identity", "tools", "retrieval-ids", "item-metadata", "item-hash"}
	return harness.Select(body.Signals, func(s signal) bool { return slices.Contains(wanted, s.Signal) })
}

// signalsFollowTheData checks that the signals equal a fresh computation over what is left: a control environment that
// only ever saw the trace of B (the same spans, so the same coverage, counts and times).
func (fl *eraseFlow) signalsFollowTheData(t *testing.T) {
	control, controlCookie := harness.SeedOwnedTenant(t, "erase-control")
	fl.ingest(t, control.Secret, fl.turnBody(3, fl.userB, "conv-b", false))
	want := fl.signalsOf(t, harness.Credential{Cookie: controlCookie}, control)
	if len(want) == 0 {
		t.Fatal("the control environment has no signals")
	}
	harness.Equal(t, "signals", fl.signalsOf(t, fl.cred, fl.tenant), want)
	harness.Equal(t, "spans of A", harness.Count(t,
		`select count(*)::int from span where environment_id = $1 and end_user_ref = $2`, fl.tenant.EnvironmentID, fl.userA), 0)
	conversations, traces := fl.principals(t, fl.cred, fl.tenant), fl.traces(t, fl.cred, fl.tenant)
	harness.AssertHas(t, "conversations", conversations, fl.userB)
	harness.AssertLacks(t, "conversations", conversations, fl.userA)
	harness.AssertHas(t, "traces", traces, harness.TraceOf(3))
	harness.AssertLacks(t, "traces", traces, fl.traceA...)
}

// pendingBlocks checks that nothing is erased yet, that the lookup shows the request and that a second one is a 409.
func (fl *eraseFlow) pendingBlocks(t *testing.T) {
	env := fl.tenant.EnvironmentID
	harness.Equal(t, "ledger payloads of A", harness.Count(t,
		`select count(*)::int from evidence_event where environment_id = $1 and trace_id = any($2) and redacted_at is null`, env, fl.traceA), 3)
	if harness.Count(t, `select count(*)::int from span_text where environment_id = $1 and value = $2`, env, "private text of "+fl.userA) == 0 {
		t.Error("the text of A is gone before the grace period")
	}
	pending := harness.OK[erasureSearch](t, fl.act(t, fl.cred, fl.tenant.ProjectID, "search", fl.userA))
	harness.Equal(t, "pending", harness.Deref(t, pending.Pending, "pending").UserID, fl.userA)
	before := harness.SnapshotTenant(t, fl.tenant.TenantID)
	harness.AssertCode(t, fl.act(t, fl.cred, fl.tenant.ProjectID, "erase", fl.userA), http.StatusConflict, "CONFLICT")
	harness.AssertUnchanged(t, fl.tenant.TenantID, before)
}

// lateSpansStayHidden checks that new spans of an erased trace, and a new trace of A, are hidden while the request is
// pending: the trace joins the request in the append transaction (no wait for the sweep).
func (fl *eraseFlow) lateSpansStayHidden(t *testing.T) {
	env := fl.tenant.EnvironmentID
	fl.ingest(t, fl.tenant.Secret, fl.turnBody(1, fl.userA, "conv-a", false))
	harness.Equal(t, "span rows of the erased trace", spanTraceCount(t, env, harness.TraceOf(1)), 0)
	harness.AssertLacks(t, "traces", fl.traces(t, fl.cred, fl.tenant), harness.TraceOf(1))
	fl.ingest(t, fl.tenant.Secret, fl.turnBody(4, fl.userA, "conv-a", false))
	harness.Equal(t, "request rows of the new trace", harness.Count(t,
		`select count(*)::int from end_user_erasure_trace where tenant_id = $1 and trace_id = $2`, fl.tenant.TenantID, harness.TraceOf(4)), 1)
	harness.Equal(t, "span rows of the new trace", spanTraceCount(t, env, harness.TraceOf(4)), 0)
	harness.AssertLacks(t, "traces", fl.traces(t, fl.cred, fl.tenant), harness.TraceOf(4))
}

// cancel checks that A comes back, that a second cancel is a 404 and that the cancel is audited with no user data.
func (fl *eraseFlow) cancel(t *testing.T) {
	cancelled := harness.OK[erasureResult](t, fl.act(t, fl.cred, fl.tenant.ProjectID, "erase/cancel", fl.userA))
	harness.Equal(t, "status", cancelled.Status, "cancelled")
	harness.AssertHas(t, "conversations", fl.principals(t, fl.cred, fl.tenant), fl.userA, fl.userB)
	harness.AssertHas(t, "traces", fl.traces(t, fl.cred, fl.tenant), append(fl.traceA, harness.TraceOf(3), harness.TraceOf(4))...)
	harness.AssertCode(t, fl.act(t, fl.cred, fl.tenant.ProjectID, "erase/cancel", fl.userA), http.StatusNotFound, "NOT_FOUND")
	// The cancel is audited, with no user data (as the request is).
	row := harness.Only(t, harness.TenantPurgeAudit(t, fl.tenant.TenantID, "cancelled"), "cancelled audit rows")
	harness.Equal(t, "scope", row.Scope, "end_user")
	harness.Equal(t, "project", row.ProjectID, &fl.tenant.ProjectID)
	if row.EnvironmentID != nil || row.RowCounts == nil || len(row.RowCounts) != 0 {
		t.Errorf("audit row %+v: want no environment and empty row counts", row)
	}
	if by := harness.Deref(t, row.RequestedBy, "requested_by"); !strings.HasPrefix(by, "usr-") {
		t.Errorf("requested_by %q is not a user id", by)
	}
	if strings.Contains(harness.JSON(t, row), fl.userA) {
		t.Error("the cancel audit row names the user")
	}
}

// eraseAfterGrace erases again, lets the grace period pass (the test moves the clock), refuses a late cancel and
// runs the sweep.
func (fl *eraseFlow) eraseAfterGrace(t *testing.T) {
	harness.OK[erasureResult](t, fl.act(t, fl.cred, fl.tenant.ProjectID, "erase", fl.userA))
	ageErasures(t, fl.tenant.TenantID, "")
	// Too late to cancel once the grace period is over.
	harness.AssertCode(t, fl.act(t, fl.cred, fl.tenant.ProjectID, "erase/cancel", fl.userA), http.StatusConflict, "CONFLICT")
	harness.RunTaskUntil(t, fl.s, harness.TaskPurgeSweep, func() bool { return erasuresDone(t, fl.tenant.TenantID) == 1 }, 0)
}

// tombstones checks that no table links to A any more and that the tombstones keep the chain rows.
func (fl *eraseFlow) tombstones(t *testing.T) {
	env := fl.tenant.EnvironmentID
	harness.Equal(t, "tables that mention the user", harness.TablesMentioning(t, fl.userA), []string(nil))
	harness.Equal(t, "tables that mention the text", harness.TablesMentioning(t, "private text of "+fl.userA), []string(nil))
	rows := harness.Rows[struct {
		TraceID     *string         `db:"trace_id"`
		SpanID      *string         `db:"span_id"`
		EventTime   *time.Time      `db:"event_time"`
		Payload     json.RawMessage `db:"payload"`
		Hash        string          `db:"hash"`
		ContentHash string          `db:"content_hash"`
	}](t, `select trace_id, span_id, event_time, payload, hash, content_hash from evidence_event
		where environment_id = $1 and redacted_at is not null`, env)
	if len(rows) != 5 {
		t.Fatalf("%d tombstones, want 5", len(rows))
	}
	for i, row := range rows {
		if row.TraceID != nil || row.SpanID != nil || row.EventTime != nil {
			t.Errorf("tombstone %d keeps %v %v %v", i, row.TraceID, row.SpanID, row.EventTime)
		}
		harness.Equal(t, "payload", harness.JSONValue(t, row.Payload), any(map[string]any{"redacted": true}))
		if row.Hash == "" || row.ContentHash == "" {
			t.Errorf("tombstone %d lost its hash", i)
		}
	}
	harness.Equal(t, "text rows of A", traceRows(t, "span_text", env, fl.traceA...), 0)
	harness.Equal(t, "span rows of A", traceRows(t, "span", env, fl.traceA...), 0)
	harness.Equal(t, "request trace rows", harness.Count(t, `select count(*)::int from end_user_erasure_trace where tenant_id = $1`, fl.tenant.TenantID), 0)
}

// leftBehind checks that B is intact and that the audit row holds counts and no user.
func (fl *eraseFlow) leftBehind(t *testing.T) {
	env := fl.tenant.EnvironmentID
	conversations := fl.principals(t, fl.cred, fl.tenant)
	harness.AssertHas(t, "conversations", conversations, fl.userB)
	harness.AssertLacks(t, "conversations", conversations, fl.userA)
	harness.Equal(t, "traces", fl.traces(t, fl.cred, fl.tenant), []string{harness.TraceOf(3)})
	if harness.Count(t, `select count(*)::int from span_text where environment_id = $1 and value = $2`, env, "private text of "+fl.userB) == 0 {
		t.Error("the text of B is gone")
	}
	harness.Equal(t, "ledger rows of B", harness.Count(t,
		`select count(*)::int from evidence_event where environment_id = $1 and trace_id = $2 and redacted_at is null`, env, harness.TraceOf(3)), 1)
	audit := harness.First(t, harness.Rows[harness.AuditRow](t, `select event, scope, project_id, environment_id, requested_by, requested_at, complete, row_counts
		from purge_audit where tenant_id = $1 and scope = 'end_user' and event = 'purged'`, fl.tenant.TenantID), "purged audit rows")
	if !audit.Complete || audit.RowCounts["traces"] != 3 || audit.RowCounts["spans"] != 5 {
		t.Errorf("purged audit %+v: want complete with 3 traces and 5 spans", audit)
	}
}

// chainAndExport checks that the chain verifies through the tombstones and that the export carries them as tombstones.
func (fl *eraseFlow) chainAndExport(t *testing.T) {
	verify := harness.OK[harness.VerifyBody](t, harness.Get(t, fl.s, fl.cred, envPath(fl.tenant)+"/chain/verify"))
	if !verify.OK {
		t.Errorf("the chain does not verify: %+v", verify)
	}
	body := harness.Get(t, fl.s, fl.cred, harness.ProjectsPath+"/"+fl.tenant.ProjectID+"/export").RequireStatus(t, http.StatusOK).Body
	lines := harness.ParseExportLines(t, string(body))
	redacted := harness.Select(lines, func(l harness.ExportLine) bool { return l.Type == "event" && l.RedactedAt != nil })
	harness.Equal(t, "tombstone lines", len(redacted), 5)
	for _, l := range redacted {
		if l.TraceID != nil {
			t.Errorf("tombstone line keeps trace %s", *l.TraceID)
		}
		harness.Equal(t, "payload", harness.JSONValue(t, l.Payload), any(map[string]any{"redacted": true}))
	}
	if strings.Contains(string(body), fl.userA) {
		t.Error("the export still holds the user")
	}
}
