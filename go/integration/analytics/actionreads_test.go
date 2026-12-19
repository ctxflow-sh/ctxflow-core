//go:build integration

package analytics

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// scenarioCall is a call of the action scenario, as the calls list shows it.
type scenarioCall struct {
	Tool, Status string
	User         *string
	Conversation *string
	Turn         string
	At           string
	Access       string
}

// scenarioCallOf is the scenarioCall of a row of the calls list.
func scenarioCallOf(c actionCallRow) scenarioCall {
	return scenarioCall{c.ToolName, c.Status, c.UserRef, c.ConversationKey, c.TurnRef, c.OccurredAt, c.Access}
}

// scenarioCalls are the five calls of the action scenario, newest first.
var scenarioCalls = []scenarioCall{
	{"update_order", "ok", nil, new("cc"), turnRef(harness.ActionTurn3), "2026-11-21T09:00:01.000Z", "write"},
	{"get_order", "ok", new("bob"), new("cb"), turnRef(harness.ActionTurn2), "2026-11-20T10:00:01.000Z", "read"},
	{"get_order", "error", new("alice"), new("ca"), turnRef(harness.ActionTurn1), "2026-11-20T09:00:02.000Z", "unknown"},
	{"get_order", "ok", new("alice"), new("ca"), turnRef(harness.ActionTurn1), "2026-11-20T09:00:01.000Z", "read"},
	{"update_order", "ok", new("alice"), new("ca"), turnRef(harness.ActionTurn1), "2026-11-20T09:00:00.100Z", "write"},
}

// toolTarget is a destination of a tool.
type toolTarget struct {
	Protocol string `json:"protocol"`
	Method   string `json:"method"`
	Host     string `json:"host"`
	Target   string `json:"target"`
	Calls    int    `json:"calls"`
	Access   string `json:"access"`
}

// toolStat is a tool of GET .../actions/tools.
type toolStat struct {
	ToolName    string `json:"toolName"`
	Calls       int    `json:"calls"`
	Failures    int    `json:"failures"`
	Reads       int    `json:"reads"`
	Writes      int    `json:"writes"`
	Unknown     int    `json:"unknown"`
	TargetCount int    `json:"targetCount"`
	Duration    struct {
		MedianMs *float64 `json:"medianMs"`
	} `json:"duration"`
	Targets []toolTarget `json:"targets"`
}

// window is the window a read applied.
type window struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// toolStatsPage is a page of GET .../actions/tools.
type toolStatsPage struct {
	Items       []toolStat `json:"items"`
	ToolCount   int        `json:"toolCount"`
	NextOffset  *int       `json:"nextOffset"`
	Unavailable *string    `json:"unavailable"`
	Window      window     `json:"window"`
}

// toolTargetsPage is a page of GET .../actions/tools/targets.
type toolTargetsPage struct {
	Items       []toolTarget `json:"items"`
	TargetCount int          `json:"targetCount"`
	NextOffset  *int         `json:"nextOffset"`
}

// actionReads is organization A of a world with the action scenario in one environment and an empty one.
type actionReads struct {
	s              *harness.Server
	w              *harness.World
	actions, empty harness.Tenant
	viewer         harness.Credential
}

func TestActionReads(t *testing.T) {
	r := &actionReads{s: harness.StartServer(t)}
	r.w = harness.SeedWorld(t, r.s)
	r.actions, r.empty = harness.SeedEnvironment(t, r.w.A.Tenant, "actions"), harness.SeedEnvironment(t, r.w.A.Tenant, "empty")
	r.viewer = r.w.A.As(harness.RoleViewer)
	// two tool calls exist twice: a first version named draft_tool, then the final one
	harness.IngestActionScenario(t, r.s, r.actions)

	t.Run("calls", func(t *testing.T) {
		t.Run("lists the tool calls newest first, on the latest version of each span", r.callsNewestFirst)
		t.Run("gives each call the id the turn page names it with, and the conversation ref of the conversations list", r.callIDs)
		t.Run("filters by user, by unattributed and by window", r.callFilters)
		t.Run("pages with a cursor: the pages joined are the whole list, in order", r.callPages)
		t.Run("rejects `user` together with `unattributed` (contract: they are exclusive)", r.callExclusive)
		t.Run("is empty for an environment with no calls", r.callsEmpty)
	})
	t.Run("tools", func(t *testing.T) {
		t.Run("counts the calls per tool: reads, writes, unknown, failures, median duration and destinations", r.toolCounts)
		t.Run("filters by window and by agent", r.toolFilters)
		t.Run("is empty for an environment with no calls", r.toolsEmpty)
	})
	t.Run("tool targets", func(t *testing.T) {
		t.Run("lists the destinations of one tool, most calls first, a page at a time from offset", r.targets)
	})
	t.Run("users", func(t *testing.T) {
		t.Run("counts calls, failures and remote or local per user, the unattributed bucket and the whole-slice summary", r.users)
	})
}

// callTools lists the tool of each call the query reads.
func (r *actionReads) callTools(t *testing.T, query string) []string {
	t.Helper()
	return harness.Pluck(readActions[actionCallsPage](t, r.s, r.viewer, r.actions, "/calls", query).Items, func(c actionCallRow) string { return c.ToolName })
}

func (r *actionReads) callsNewestFirst(t *testing.T) {
	before := harness.SnapshotTenant(t, r.w.A.Tenant.TenantID)
	page := readActions[actionCallsPage](t, r.s, r.viewer, r.actions, "/calls", harness.RangeAll.Query())
	if page.Unavailable != nil || page.NextCursor != nil {
		t.Errorf("unavailable %v, nextCursor %v, want none", page.Unavailable, page.NextCursor)
	}
	harness.Equal(t, "calls", harness.Pluck(page.Items, scenarioCallOf), scenarioCalls)
	for _, c := range page.Items {
		if c.Remote || harness.Deref(t, c.AgentID, "agentId") != "ops" {
			t.Errorf("call %s: remote %v, agent %v, want a local call of ops", c.ID, c.Remote, c.AgentID)
		}
	}
	harness.AssertUnchanged(t, r.w.A.Tenant.TenantID, before)
}

// turnToolCall is a tool call of a turn, as the turn page names it.
type turnToolCall struct {
	SpanRef  string `json:"spanRef"`
	ToolName string `json:"toolName"`
}

func (r *actionReads) callIDs(t *testing.T) {
	listed := readActions[actionCallsPage](t, r.s, r.viewer, r.actions, "/calls", harness.RangeAll.Query())
	conversations := harness.OK[page[conversationRow]](t, harness.Get(t, r.s, r.viewer,
		"/api/v1/environments/"+r.actions.EnvironmentID+"/conversations?"+harness.RangeAll.Query()))
	refOf := map[string]string{}
	for _, c := range conversations.Items {
		refOf[c.Key] = c.Ref
	}
	for _, call := range listed.Items {
		turn := harness.OK[struct {
			ToolCalls []turnToolCall `json:"toolCalls"`
		}](t, harness.Get(t, r.s, r.viewer, "/api/v1/environments/"+r.actions.EnvironmentID+"/turns/"+call.TurnRef))
		view := harness.Find(t, turn.ToolCalls, "the call "+call.ID+" in its turn", func(v turnToolCall) bool { return v.SpanRef == call.ID })
		harness.Equal(t, "tool of call "+call.ID, view.ToolName, call.ToolName)
		harness.Equal(t, "span ref of call "+call.ID, call.Span.SpanRef, call.ID)
		harness.Equal(t, "conversation ref of call "+call.ID, harness.Deref(t, call.ConversationRef, "conversationRef"),
			refOf[harness.Deref(t, call.ConversationKey, "conversationKey")])
	}
}

func (r *actionReads) callFilters(t *testing.T) {
	all := harness.RangeAll.Query()
	for _, c := range []struct {
		name, query string
		want        []string
	}{
		{"user alice", all + "&user=alice", []string{"get_order", "get_order", "update_order"}},
		{"user bob", all + "&user=bob", []string{"get_order"}},
		{"unattributed", all + "&unattributed=true", []string{"update_order"}},
		{"day 1", harness.RangeD1.Query(), []string{"get_order", "get_order", "get_order", "update_order"}},
		{"day 2", harness.RangeD2.Query(), []string{"update_order"}},
		{"a day with no data", harness.RangeNone.Query(), []string{}},
		{"an unknown user", all + "&user=nobody", []string{}},
	} {
		harness.Equal(t, c.name, r.callTools(t, c.query), c.want)
	}
}

func (r *actionReads) callPages(t *testing.T) {
	whole := readActions[actionCallsPage](t, r.s, r.viewer, r.actions, "/calls", harness.RangeAll.Query())
	var seen []string
	cursor, pages := "", 0
	for {
		query := harness.RangeAll.Query() + "&limit=2"
		if cursor != "" {
			query += "&cursor=" + url.QueryEscape(cursor)
		}
		p := readActions[actionCallsPage](t, r.s, r.viewer, r.actions, "/calls", query)
		seen = append(seen, harness.Pluck(p.Items, func(c actionCallRow) string { return c.ID })...)
		pages++
		if p.NextCursor == nil || pages >= 10 {
			break
		}
		cursor = *p.NextCursor
	}
	harness.Equal(t, "pages", pages, 3)
	harness.Equal(t, "calls of the pages", seen, harness.Pluck(whole.Items, func(c actionCallRow) string { return c.ID }))
}

func (r *actionReads) callExclusive(t *testing.T) {
	before := harness.SnapshotTenant(t, r.w.A.Tenant.TenantID)
	resp := harness.Get(t, r.s, r.viewer, actionsBase(r.actions)+"/calls?"+harness.RangeAll.Query()+"&user=alice&unattributed=true")
	harness.AssertCode(t, resp, http.StatusBadRequest, "VALIDATION")
	harness.AssertUnchanged(t, r.w.A.Tenant.TenantID, before)
}

func (r *actionReads) callsEmpty(t *testing.T) {
	harness.Equal(t, "calls", readActions[actionCallsPage](t, r.s, r.viewer, r.empty, "/calls", harness.RangeAll.Query()).Items, []actionCallRow{})
}

// targetPairs is the protocol, target and calls of each destination.
func targetPairs(targets []toolTarget) [][3]any {
	return harness.Pluck(targets, func(t toolTarget) [3]any { return [3]any{t.Protocol, t.Target, t.Calls} })
}

func (r *actionReads) toolCounts(t *testing.T) {
	before := harness.SnapshotTenant(t, r.w.A.Tenant.TenantID)
	page := readActions[toolStatsPage](t, r.s, r.viewer, r.actions, "/tools", harness.RangeAll.Query())
	if page.Unavailable != nil || page.NextOffset != nil {
		t.Errorf("unavailable %v, nextOffset %v, want none", page.Unavailable, page.NextOffset)
	}
	harness.Equal(t, "toolCount", page.ToolCount, 2)
	harness.Equal(t, "window", page.Window, window(harness.RangeAll))
	if len(page.Items) != 2 {
		t.Fatalf("%d tools, want 2: %+v", len(page.Items), page.Items)
	}
	get, upd := page.Items[0], page.Items[1]
	harness.Equal(t, "get_order counts", [8]any{get.ToolName, get.Calls, get.Failures, get.Reads, get.Writes, get.Unknown, get.TargetCount, harness.Deref(t, get.Duration.MedianMs, "medianMs")},
		[8]any{"get_order", 3, 1, 2, 0, 1, 1, 300.0})
	harness.Equal(t, "get_order targets", get.Targets, []toolTarget{
		{Protocol: "http", Method: "GET", Host: "api.example.com", Target: "/orders/{id}", Calls: 2, Access: "read"},
	})
	harness.Equal(t, "update_order counts", [7]any{upd.ToolName, upd.Calls, upd.Failures, upd.Reads, upd.Writes, upd.Unknown, upd.TargetCount},
		[7]any{"update_order", 2, 0, 0, 2, 0, 2})
	harness.Equal(t, "update_order targets", targetPairs(upd.Targets), [][3]any{{"http", "/customers/{id}", 2}, {"db", "client.orders", 1}})
	harness.AssertUnchanged(t, r.w.A.Tenant.TenantID, before)
}

func (r *actionReads) toolFilters(t *testing.T) {
	d2 := readActions[toolStatsPage](t, r.s, r.viewer, r.actions, "/tools", harness.RangeD2.Query())
	harness.Equal(t, "tools of day 2", harness.Pluck(d2.Items, func(i toolStat) [2]any { return [2]any{i.ToolName, i.Calls} }), [][2]any{{"update_order", 1}})
	harness.Equal(t, "tools of a day with no data", readActions[toolStatsPage](t, r.s, r.viewer, r.actions, "/tools", harness.RangeNone.Query()).Items, []toolStat{})
	harness.Equal(t, "tools of the agent ops", readActions[toolStatsPage](t, r.s, r.viewer, r.actions, "/tools", harness.RangeAll.Query()+"&agent=ops").ToolCount, 2)
}

func (r *actionReads) toolsEmpty(t *testing.T) {
	harness.Equal(t, "tools", readActions[toolStatsPage](t, r.s, r.viewer, r.empty, "/tools", harness.RangeAll.Query()).Items, []toolStat{})
}

func (r *actionReads) targets(t *testing.T) {
	read := func(extra string) toolTargetsPage {
		query := harness.RangeAll.Query() + "&toolName=update_order" + extra
		return readActions[toolTargetsPage](t, r.s, r.viewer, r.actions, "/tools/targets", query)
	}
	all := read("")
	harness.Equal(t, "targetCount", all.TargetCount, 2)
	if all.NextOffset != nil {
		t.Errorf("nextOffset %d, want none", *all.NextOffset)
	}
	harness.Equal(t, "targets", harness.Pluck(all.Items, func(i toolTarget) [5]any { return [5]any{i.Protocol, i.Method, i.Target, i.Calls, i.Access} }),
		[][5]any{{"http", "POST", "/customers/{id}", 2, "write"}, {"db", "UPDATE", "client.orders", 1, "write"}})
	targetNames := func(p toolTargetsPage) []string {
		return harness.Pluck(p.Items, func(i toolTarget) string { return i.Target })
	}
	first := read("&limit=1")
	harness.Equal(t, "first page", targetNames(first), []string{"/customers/{id}"})
	harness.Equal(t, "nextOffset of the first page", harness.Deref(t, first.NextOffset, "nextOffset"), 1)
	second := read("&limit=1&offset=1")
	harness.Equal(t, "second page", targetNames(second), []string{"client.orders"})
	if second.NextOffset != nil {
		t.Errorf("nextOffset %d, want none", *second.NextOffset)
	}
}

func (r *actionReads) users(t *testing.T) {
	page := readActions[actionUsersPage](t, r.s, r.viewer, r.actions, "/users", harness.RangeAll.Query())
	harness.Equal(t, "users", page.Items, []userTotals{
		{actionTotals{Calls: 3, Failures: 1, LocalCalls: 3}, "alice"},
		{actionTotals{Calls: 1, LocalCalls: 1}, "bob"},
	})
	harness.Equal(t, "unattributed", harness.Deref(t, page.Unattributed, "unattributed"), actionTotals{Calls: 1, LocalCalls: 1})
	summary := harness.Deref(t, page.Summary, "summary")
	harness.Equal(t, "totals", summary.Totals.actionTotals, actionTotals{Calls: 5, Failures: 1, LocalCalls: 5})
	harness.Equal(t, "users in the summary", summary.Users, 2)
	type byTool = struct {
		ToolName string `json:"toolName"`
		Calls    int    `json:"calls"`
		Failures int    `json:"failures"`
	}
	harness.Equal(t, "calls per tool", harness.Deref(t, summary.ByTool, "byTool"), []byTool{{"get_order", 3, 1}, {"update_order", 2, 0}})
	if !strings.HasPrefix(summary.Totals.LastCallAt, "2026-11-21T09:00:") {
		t.Errorf("lastCallAt %q, want a time of 2026-11-21 09:00", summary.Totals.LastCallAt)
	}
	if page.NextCursor != nil || page.Unavailable != nil {
		t.Errorf("nextCursor %v, unavailable %v, want none", page.NextCursor, page.Unavailable)
	}
}
