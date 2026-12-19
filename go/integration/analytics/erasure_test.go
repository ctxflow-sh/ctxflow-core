//go:build integration

package analytics

import (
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

// items reads a list of the environment in the window.
func readItems[T any](t *testing.T, e *erasureSuite, route, extra string) []T {
	t.Helper()
	path := "/api/v1/environments/" + e.env.EnvironmentID + "/" + route + "?" + e.around + extra
	return harness.OK[page[T]](t, harness.Get(t, e.s, e.owner, path)).Items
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
	base := "/api/v1/environments/" + e.env.EnvironmentID
	turn := base + "/turns/" + turnRef(harness.ErasureCarol)
	return []string{turn, turn + "/text", turn + "/neighbours", base + "/traces/" + trace.TraceRef, base + "/conversations/" + conversation.Ref + "/turns"}
}

func (a *accessSuite) pendingErasure(t *testing.T) {
	now := time.Now()
	// a window around now: the scenario is received now and nothing moves its receipt time
	e := &erasureSuite{
		accessSuite: a, env: harness.SeedEnvironment(t, a.w.A.Tenant, "erasure"),
		around: "from=" + isoMs(now.Add(-24*time.Hour)) + "&to=" + isoMs(now.Add(time.Hour)),
	}
	harness.IngestErasureScenario(t, a.s, e.env, now)
	t.Run("shows both users, then hides carol's lists and details at once, and shows them again after the cancel", e.hidesAndRestores)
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

	erase := "/api/v1/projects/" + e.env.ProjectID + "/end-users/erase"
	harness.API(t, e.s, e.owner, http.MethodPost, erase, map[string]any{"userId": "carol"}).RequireStatus(t, http.StatusOK)
	harness.Equal(t, "lists while the erasure is pending", e.lists(t), erasureLists{
		Conversations: []string{"c-dave"}, Calls: []string{"t_dave"}, Tools: []string{"t_dave"}, Users: []string{"dave"},
		Traces: []string{dave}, Spans: ofTrace(before.Spans, dave),
	})
	e.assertDetails(t, details, http.StatusNotFound)
	// the other user's turn is untouched
	turn := harness.OK[harness.TurnDetail](t, harness.Get(t, e.s, e.owner,
		"/api/v1/environments/"+e.env.EnvironmentID+"/turns/"+turnRef(harness.ErasureDave)))
	names := make([]string, len(turn.ToolCalls))
	for i, c := range turn.ToolCalls {
		names[i] = c.ToolName
	}
	harness.Equal(t, "tool calls of dave", names, []string{"t_dave"})

	harness.API(t, e.s, e.owner, http.MethodPost, erase+"/cancel", map[string]any{"userId": "carol"}).RequireStatus(t, http.StatusOK)
	harness.Equal(t, "lists after the cancel", e.lists(t), before)
	e.assertDetails(t, details, http.StatusOK)
	neighbours := readNeighbours(t, e.s, e.owner, e.env.EnvironmentID, harness.ErasureCarol, 0)
	harness.Equal(t, "neighbours of carol's turn", turnRefs(neighbours), []string{turnRef(harness.ErasureCarol)})
}
