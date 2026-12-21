//go:build integration

package analyticsaccess

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// toolRow is a row of the tool calls or the tool stats, and userRow a user of the action users, as these tests read them.
type (
	toolRow struct {
		ToolName string `json:"toolName"`
	}
	userRow struct {
		UserRef string `json:"userRef"`
	}
)

// erasureLists is what the lists of an environment show: the sorted conversation keys, tool names of the calls and of
// the tool stats, user refs, trace ids, and spans as trace id and span id.
type erasureLists struct {
	Conversations, Calls, Tools, Users, Traces, Spans []string
}

// erasureSuite is an environment with two users, dave and carol, read in a window around now.
type erasureSuite struct {
	*accessSuite
	env    harness.Tenant
	around string
}

// readItems reads a list of the environment in the window.
func readItems[T any](t *testing.T, e *erasureSuite, route, extra string) []T {
	t.Helper()
	path := e.env.API() + "/" + route + "?" + e.around + extra
	return harness.OK[harness.Page[T]](t, harness.Get(t, e.s, e.owner, path)).Items
}

// lists reads the conversations, calls, tools, users, traces and spans of the environment.
func (e *erasureSuite) lists(t *testing.T) erasureLists {
	t.Helper()
	return erasureLists{
		Conversations: keysOf(readItems[conversationRow](t, e, "conversations", ""), func(c conversationRow) string { return c.Key }),
		Calls:         keysOf(readItems[toolRow](t, e, "actions/calls", ""), func(c toolRow) string { return c.ToolName }),
		Tools:         keysOf(readItems[toolRow](t, e, "actions/tools", ""), func(c toolRow) string { return c.ToolName }),
		Users:         keysOf(readItems[userRow](t, e, "actions/users", ""), func(u userRow) string { return u.UserRef }),
		Traces:        keysOf(readItems[traceRow](t, e, "traces", ""), func(tr traceRow) string { return tr.TraceID }),
		Spans:         keysOf(readItems[spanRow](t, e, "spans", "&limit=100"), func(s spanRow) string { return s.TraceID + "/" + s.SpanID }),
	}
}

// ofTrace lists the spans of the trace id.
func ofTrace(spans []string, traceID string) []string {
	return slices.DeleteFunc(slices.Clone(spans), func(s string) bool { return !strings.HasPrefix(s, traceID) })
}

// details are the routes that show carol: her turn, its text and neighbours, her trace and her conversation.
func (e *erasureSuite) details(t *testing.T) []string {
	t.Helper()
	conversation := harness.Find(t, readItems[conversationRow](t, e, "conversations", ""), "conversation of carol",
		func(c conversationRow) bool { return c.Key == "c-carol" })
	trace := harness.Find(t, readItems[traceRow](t, e, "traces", ""), "trace of carol",
		func(tr traceRow) bool { return tr.TraceID == harness.ScenarioTraceID(harness.ErasureCarol) })
	base := e.env.API()
	turn := base + "/turns/" + harness.TurnRef(harness.ErasureCarol)
	return []string{turn, turn + "/text", turn + "/neighbours", base + "/traces/" + trace.TraceRef, base + "/conversations/" + conversation.Ref + "/turns"}
}

func (a *accessSuite) pendingErasure(t *testing.T) {
	now := time.Now()
	// a window around now: the scenario is received now and nothing moves its receipt time
	e := &erasureSuite{
		accessSuite: a, env: harness.SeedEnvironment(t, a.w.A.Tenant, "erasure"),
		around: "from=" + harness.ISOText(now.Add(-24*time.Hour)) + "&to=" + harness.ISOText(now.Add(time.Hour)),
	}
	harness.IngestErasureScenario(t, a.s, e.env, now)
	t.Run("shows both users, then hides carol's lists and details at once, and shows them again after the cancel", e.hidesAndRestores)
	t.Run("once the erasure runs, the ledger viewer reads the events of the trace as tombstones", e.tombstonesAfterErasure)
}

// assertDetails fails unless every route answers want, with NOT_FOUND when want is 404.
func (e *erasureSuite) assertDetails(t *testing.T, paths []string, want int) {
	t.Helper()
	for _, path := range paths {
		r := harness.Get(t, e.s, e.owner, path)
		if want == http.StatusNotFound {
			harness.AssertCode(t, r, want, "NOT_FOUND")
		} else if r.Status != want {
			t.Errorf("GET %s -> %d, want %d: %s", path, r.Status, want, r.Body)
		}
	}
}

func (e *erasureSuite) hidesAndRestores(t *testing.T) {
	dave, carol := harness.ScenarioTraceID(harness.ErasureDave), harness.ScenarioTraceID(harness.ErasureCarol)
	before := e.lists(t)
	harness.Equal(t, "lists before", erasureLists{
		Conversations: []string{"c-carol", "c-dave"}, Calls: []string{"t_carol", "t_dave"}, Tools: []string{"t_carol", "t_dave"},
		Users: []string{"carol", "dave"}, Traces: slices.Sorted(slices.Values([]string{dave, carol})), Spans: before.Spans,
	}, before)
	// all of carol's spans are listed: the turn, the tool call and the HTTP span that arrived first
	if got := len(ofTrace(before.Spans, carol)); got != 3 {
		t.Errorf("%d spans of carol, want 3: %v", got, before.Spans)
	}
	details := e.details(t)
	e.assertDetails(t, details, http.StatusOK)
	ledgerBefore := harness.Events(t, e.env)

	erase := "/api/v1/projects/" + e.env.ProjectID + "/end-users/erase"
	harness.API(t, e.s, e.owner, http.MethodPost, erase, map[string]any{"userId": "carol"}).RequireStatus(t, http.StatusOK)
	harness.Equal(t, "lists while the erasure is pending", e.lists(t), erasureLists{
		Conversations: []string{"c-dave"}, Calls: []string{"t_dave"}, Tools: []string{"t_dave"}, Users: []string{"dave"},
		Traces: []string{dave}, Spans: ofTrace(before.Spans, dave),
	})
	e.assertDetails(t, details, http.StatusNotFound)
	// the other user's turn is untouched
	turn := harness.OK[harness.TurnDetail](t, harness.Get(t, e.s, e.owner,
		e.env.API()+"/turns/"+harness.TurnRef(harness.ErasureDave)))
	harness.Equal(t, "tool calls of dave", harness.Pluck(turn.ToolCalls, func(c harness.ToolCall) string { return c.ToolName }), []string{"t_dave"})

	e.assertLedgerHidden(t, ledgerBefore, carol)
	harness.API(t, e.s, e.owner, http.MethodPost, erase+"/cancel", map[string]any{"userId": "carol"}).RequireStatus(t, http.StatusOK)
	harness.Equal(t, "lists after the cancel", e.lists(t), before)
	e.assertDetails(t, details, http.StatusOK)
	harness.AssertLedgerEvents(t, "ledger after the cancel", e.ledgerPage(t, "limit", "100").Events, newestFirst(ledgerBefore))
	neighbours := harness.ReadNeighbours(t, e.s, e.owner, e.env.EnvironmentID, harness.ErasureCarol, 0)
	harness.Equal(t, "neighbours of carol's turn", harness.TurnRefs(neighbours), []string{harness.TurnRef(harness.ErasureCarol)})
}

// newestFirst is rows in reverse order.
func newestFirst(rows []harness.EventRow) []harness.EventRow {
	out := slices.Clone(rows)
	slices.Reverse(out)
	return out
}

// ledgerPage reads the list of ledger events of the environment as the owner.
func (e *erasureSuite) ledgerPage(t *testing.T, pairs ...string) harness.LedgerPage {
	t.Helper()
	return harness.LedgerList(t, e.s, e.owner, e.env, pairs...)
}

// ledgerRead reads one ledger route of the environment as the owner.
func (e *erasureSuite) ledgerRead(t *testing.T, route string) harness.Resp {
	t.Helper()
	return harness.Get(t, e.s, e.owner, harness.LedgerPath(e.env, route))
}

// assertLedgerHidden checks, while the erasure of the trace is pending, that the list, get and find reads return no
// event of the trace, that the page still fills to its limit with readable events, and that the timeline still counts
// every event (a count reveals no content).
func (e *erasureSuite) assertLedgerHidden(t *testing.T, rows []harness.EventRow, trace string) {
	t.Helper()
	hidden := harness.Select(rows, func(r harness.EventRow) bool { return r.TraceID != nil && *r.TraceID == trace })
	readable := harness.Select(rows, func(r harness.EventRow) bool { return r.TraceID == nil || *r.TraceID != trace })
	if len(hidden) == 0 || len(readable) < 3 {
		t.Fatalf("%d events of the trace and %d of others: the case needs both", len(hidden), len(readable))
	}
	all := e.ledgerPage(t, "limit", "100")
	harness.AssertLedgerEvents(t, "events while pending", all.Events, newestFirst(readable))
	harness.Equal(t, "head while pending", all.Head, harness.LedgerHead{Seq: len(rows), Hash: &rows[len(rows)-1].Hash})
	// a page of the size of the readable events is full, and a page of one less leaves an older cursor
	limit := fmt.Sprint(len(readable))
	full := e.ledgerPage(t, "limit", limit)
	harness.AssertLedgerEvents(t, "full page", full.Events, newestFirst(readable))
	harness.Equal(t, "older cursor of a full page", full.OlderCursor, (*string)(nil))
	short := e.ledgerPage(t, "limit", fmt.Sprint(len(readable)-1))
	harness.Equal(t, "events of a page one short", len(short.Events), len(readable)-1)
	if short.OlderCursor == nil {
		t.Error("a page one short of the readable events has no older cursor")
	}
	for _, row := range hidden {
		harness.AssertCode(t, e.ledgerRead(t, fmt.Sprintf("events/%d", row.Seq)), http.StatusNotFound, "NOT_FOUND")
		harness.AssertCode(t, e.ledgerRead(t, "hashes/"+row.Hash), http.StatusNotFound, "NOT_FOUND")
	}
	hiddenNext := 0
	hiddenSeqs := harness.Pluck(hidden, func(r harness.EventRow) int { return r.Seq })
	for _, row := range readable {
		event := harness.OK[harness.LedgerEvent](t, e.ledgerRead(t, fmt.Sprintf("events/%d", row.Seq)))
		// nextHash is the hash of seq + 1 even when that event is hidden: a hash reveals no content
		if row.Seq < len(rows) {
			harness.Equal(t, fmt.Sprintf("next hash of seq %d", row.Seq), event.NextHash, &rows[row.Seq].Hash)
			if slices.Contains(hiddenSeqs, row.Seq+1) {
				hiddenNext++
			}
		}
	}
	if hiddenNext == 0 {
		t.Fatal("no readable event is followed by a hidden one: the case does not cover nextHash")
	}
	// the timeline counts the events of the hidden trace too: the window is the receipt time of the events
	tl := harness.LedgerTimelineOf(t, e.s, e.owner, e.env, "from", harness.ISOText(time.Now().Add(-24*time.Hour)), "to", harness.ISOText(time.Now().Add(time.Hour)), "buckets", "1")
	harness.Equal(t, "events counted while pending", harness.Only(t, tl.Buckets, "bucket").Events, len(rows))
}

// tombstonesAfterErasure erases carol, lets the grace period pass, runs the purge sweep and checks that her events read
// as tombstones (redacted, no identity, no refs, the chain fields unchanged) by seq, by hash and in the list.
func (e *erasureSuite) tombstonesAfterErasure(t *testing.T) {
	carol := harness.ScenarioTraceID(harness.ErasureCarol)
	rows := harness.Events(t, e.env)
	ours := harness.Select(rows, func(r harness.EventRow) bool { return r.TraceID != nil && *r.TraceID == carol })
	if len(ours) == 0 {
		t.Fatal("no ledger event of carol")
	}
	erase := "/api/v1/projects/" + e.env.ProjectID + "/end-users/erase"
	harness.API(t, e.s, e.owner, http.MethodPost, erase, map[string]any{"userId": "carol"}).RequireStatus(t, http.StatusOK)
	// the erasure runs after its grace period: the request is aged by SQL
	harness.Exec(t, `update end_user_erasure set requested_at = now() - interval '8 days' where tenant_id = $1 and status = 'pending'`, e.env.TenantID)
	harness.RunTaskUntil(t, e.s, harness.TaskPurgeSweep, func() bool {
		return harness.One[int](t, `select count(*)::int from evidence_event where environment_id = $1 and trace_id = $2`, e.env.EnvironmentID, carol) == 0
	}, 0)

	tombstones := harness.Select(harness.Events(t, e.env), func(r harness.EventRow) bool { return r.RedactedAt != nil })
	harness.Equal(t, "tombstones", harness.Pluck(tombstones, func(r harness.EventRow) int { return r.Seq }), harness.Pluck(ours, func(r harness.EventRow) int { return r.Seq }))
	for _, row := range ours {
		want := harness.LedgerSummaryOf(row)
		want.Redacted = true
		bySeq := harness.OK[harness.LedgerEvent](t, e.ledgerRead(t, fmt.Sprintf("events/%d", row.Seq)))
		harness.Equal(t, "tombstone", [8]any{bySeq.Seq, bySeq.Kind, bySeq.Redacted, bySeq.TraceID, bySeq.SpanID, bySeq.EventTime, bySeq.TraceRef, bySeq.SpanRef},
			[8]any{row.Seq, "span", true, (*string)(nil), (*string)(nil), (*time.Time)(nil), (*string)(nil), (*string)(nil)})
		harness.Equal(t, "payload", harness.JSONValue(t, bySeq.Payload), any(map[string]any{"redacted": true}))
		harness.Equal(t, "links of a tombstone", [2]*string{bySeq.ResourceHash, bySeq.ScopeHash}, [2]*string{})
		harness.Equal(t, "chain fields", [3]any{bySeq.Hash, bySeq.ContentHash, bySeq.PrevHash}, [3]any{want.Hash, want.ContentHash, want.PrevHash})
		harness.Equal(t, "by hash", harness.OK[harness.LedgerEvent](t, e.ledgerRead(t, "hashes/"+row.Hash)), bySeq)
	}
	page := e.ledgerPage(t, "limit", "100")
	harness.Equal(t, "events listed", len(page.Events), len(rows))
	harness.Equal(t, "redacted events listed", harness.LedgerSeqs(harness.Select(page.Events, func(ev harness.LedgerEvent) bool { return ev.Redacted })),
		harness.Pluck(newestFirst(ours), func(r harness.EventRow) int { return r.Seq }))
}
