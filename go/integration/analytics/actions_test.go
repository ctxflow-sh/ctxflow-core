//go:build integration

package analytics

import (
	"encoding/base64"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

const (
	// actionT0 is the instant the turns of the actions suite count from, in ms (2027-01-15), and actionHour an hour.
	actionT0   = 1_800_000_000_000
	actionHour = 3_600_000
)

// toolRun is a tool call of a remote turn: the tool and whether it failed.
type toolRun struct {
	tool   string
	failed bool
}

// actionTurn is the spans of one trace of the actions suite.
type actionTurn struct {
	traceID string
	spans   []harness.SpanSpec
}

// body is the OTLP request of the turn under the service.
func (a actionTurn) body(service string) map[string]any {
	return harness.SpansBody(a.traceID, a.spans, service)
}

// actionID is the span id of the span i of the turn n.
func actionID(n, i int) string { return fmt.Sprintf("%02x%014x", n, i) }

// remoteTurn is a ctxflow turn at hour hours whose calls are remote pairs: a client agent.tool_call and a server
// mcp.tool. The identity attributes are on the turn and on the client side.
func remoteTurn(n, hour int, identity map[string]any, calls []toolRun) actionTurn {
	withIdentity := func(attrs map[string]any) map[string]any {
		maps.Copy(attrs, identity)
		return attrs
	}
	at := hour * actionHour
	spans := []harness.SpanSpec{{
		ID: actionID(n, 1), Name: "agent.turn", Scope: "ctxflow-otel", Kind: 1, From: at, To: at + 9_000,
		Attrs: withIdentity(map[string]any{"ctxflow.agent.operation": "invoke"}),
	}}
	for i, c := range calls {
		base, status := 100+i*10, "OK"
		if c.failed {
			status = "ERROR"
		}
		from := at + 1_000*(i+1)
		spans = append(spans,
			harness.SpanSpec{
				ID: actionID(n, base), Parent: actionID(n, 1), Name: "agent.tool_call", Scope: "ctxflow-otel", Kind: 1, From: from, To: from + 800,
				Attrs: withIdentity(map[string]any{"ctxflow.tool.name": c.tool, "ctxflow.tool.kind": "tool", "ctxflow.tool.status": status}),
			},
			harness.SpanSpec{
				ID: actionID(n, base+1), Parent: actionID(n, base), Name: "mcp.tool " + c.tool, Scope: "ctxflow-otel", Kind: 2, From: from + 100, To: from + 700,
				Attrs: map[string]any{"ctxflow.tool.name": c.tool, "ctxflow.tool.kind": "tool", "ctxflow.action.status": status},
			})
	}
	return actionTurn{traceID: fmt.Sprintf("%02x", n) + strings.Repeat("ab", 15), spans: spans}
}

// localTurn is an OpenInference turn at hour hours with one in-process tool span (a local call).
func localTurn(n, hour int, userID, session string) actionTurn {
	const scope = "openinference.instrumentation.langchain"
	at := hour * actionHour
	return actionTurn{traceID: fmt.Sprintf("%02x", n) + strings.Repeat("cd", 15), spans: []harness.SpanSpec{
		{
			ID: actionID(n, 1), Name: "agent", Scope: scope, Kind: 1, From: at, To: at + 9_000,
			Attrs: map[string]any{"openinference.span.kind": "AGENT", "user.id": userID, "session.id": session},
		},
		{
			ID: actionID(n, 2), Parent: actionID(n, 1), Name: "lookup", Scope: scope, Kind: 1, From: at + 1_000, To: at + 2_000,
			Attrs: map[string]any{"openinference.span.kind": "TOOL", "ctxflow.tool.name": "lookup", "ctxflow.tool.kind": "tool"},
		},
	}}
}

// Identities of the calls of the actions scenario.
func alice() map[string]any { return map[string]any{"user.id": "alice", "session.id": "conv-alice"} }
func bob() map[string]any   { return map[string]any{"user.id": "bob", "session.id": "conv-bob"} }

// nobody names no user: its calls are unattributed.
func nobody() map[string]any { return map[string]any{"session.id": "conv-nobody"} }

// actionTotals are the counts of the calls of a user, of the unattributed bucket or of the whole slice.
type actionTotals struct {
	Calls       int `json:"calls"`
	Failures    int `json:"failures"`
	RemoteCalls int `json:"remoteCalls"`
	LocalCalls  int `json:"localCalls"`
}

// sliceTotals are the counts of the whole slice, with the start of its last call.
type sliceTotals struct {
	actionTotals
	LastCallAt string `json:"lastCallAt"`
}

// userCalls is a user as [user, calls].
func userCalls(u userTotals) [2]any { return [2]any{u.UserRef, u.Calls} }

// userTotals are the counts of one user.
type userTotals struct {
	actionTotals
	UserRef string `json:"userRef"`
}

// actionUsersPage is a page of GET .../actions/users.
type actionUsersPage struct {
	Items        []userTotals  `json:"items"`
	NextCursor   *string       `json:"nextCursor"`
	Unavailable  *string       `json:"unavailable"`
	Unattributed *actionTotals `json:"unattributed"`
	Summary      *struct {
		Totals sliceTotals `json:"totals"`
		Users  int         `json:"users"`
		ByTool *[]struct {
			ToolName string `json:"toolName"`
			Calls    int    `json:"calls"`
			Failures int    `json:"failures"`
		} `json:"byTool"`
	} `json:"summary"`
}

// actionCallRow is a call of GET .../actions/calls.
type actionCallRow struct {
	ID              string   `json:"id"`
	ToolName        string   `json:"toolName"`
	Status          string   `json:"status"`
	Remote          bool     `json:"remote"`
	UserRef         *string  `json:"userRef"`
	Sides           []string `json:"sides"`
	ConversationKey *string  `json:"conversationKey"`
	ConversationRef *string  `json:"conversationRef"`
	TurnRef         string   `json:"turnRef"`
	OccurredAt      string   `json:"occurredAt"`
	Access          string   `json:"access"`
	AgentID         *string  `json:"agentId"`
	Span            struct {
		SpanRef string `json:"spanRef"`
	} `json:"span"`
}

// actionCallsPage is a page of GET .../actions/calls.
type actionCallsPage struct {
	Items       []actionCallRow `json:"items"`
	NextCursor  *string         `json:"nextCursor"`
	Unavailable *string         `json:"unavailable"`
}

// callBrief is a call as the tests of the actions compare it: the tool, status, side and user (nil: none).
type callBrief struct {
	Tool, Status string
	Remote       bool
	User         *string
}

// briefOf is the callBrief of a call.
func briefOf(c actionCallRow) callBrief { return callBrief{c.ToolName, c.Status, c.Remote, c.UserRef} }

// toolAndUser is a call as the tool and the user (nil: none).
type toolAndUser struct {
	Tool string
	User *string
}

// toolUserOf is the toolAndUser of a call.
func toolUserOf(c actionCallRow) toolAndUser { return toolAndUser{c.ToolName, c.UserRef} }

// actionsSuite is the tenants of the actions per end user: a (with the environments staging and anonymous), and b.
type actionsSuite struct {
	s                  *harness.Server
	a, b               harness.Tenant
	staging, anonymous harness.Tenant
	credA, credB       harness.Credential
}

// ingest sends the turns to the environment of tenant and makes the receipt time of its spans their event time: windows
// read the arrival of a span.
func (c *actionsSuite) ingest(t *testing.T, tenant harness.Tenant, service string, turns ...actionTurn) {
	t.Helper()
	for _, turn := range turns {
		harness.IngestOK(t, c.s, tenant.Secret, turn.body(service))
	}
	harness.AlignReceived(t, tenant.EnvironmentID)
}

func actionsBase(t harness.Tenant) string {
	return t.API() + "/actions"
}

func TestActionsPerEndUser(t *testing.T) {
	t.Parallel()
	c := &actionsSuite{s: harness.StartServer(t)}
	c.a, c.b = harness.SeedTenant(t, "act-a"), harness.SeedTenant(t, "act-b")
	c.ingest(t, c.a, "act-agent",
		// alice: 2 remote calls (1 failed) at hour 0, 1 local call at hour 3
		remoteTurn(1, 0, alice(), []toolRun{{"search_docs", false}, {"send_email", true}}),
		localTurn(4, 3, "alice", "conv-alice-2"),
		// bob: 1 remote call at hour 1
		remoteTurn(2, 1, bob(), []toolRun{{"search_docs", false}}),
		// no user: 1 remote call at hour 2
		remoteTurn(3, 2, nobody(), []toolRun{{"search_docs", false}}))
	// Tenant B declares an agent invocation with a name on its turn span (a service name never names an agent), so B has an agent A lacks.
	turnB := remoteTurn(5, 0, map[string]any{"user.id": "mallory", "session.id": "m"}, []toolRun{{"x", false}})
	turnB.spans[0].Attrs["gen_ai.operation.name"] = "invoke_agent"
	turnB.spans[0].Attrs["gen_ai.agent.name"] = "agent-b"
	c.ingest(t, c.b, "act-agent-b", turnB)
	// Same tenant and project, other environments: one with another user, one with no identity.
	c.staging, c.anonymous = harness.SeedEnvironment(t, c.a, "staging"), harness.SeedEnvironment(t, c.a, "anon")
	c.ingest(t, c.staging, "act-agent", remoteTurn(6, 0, map[string]any{"user.id": "carol", "session.id": "conv-carol"}, []toolRun{{"search_docs", false}}))
	c.ingest(t, c.anonymous, "act-agent", remoteTurn(7, 0, map[string]any{}, []toolRun{{"search_docs", false}}))
	c.credA, c.credB = harness.OwnerCredential(t, c.a), harness.OwnerCredential(t, c.b)

	t.Run("counts per user match the seeded data, with the unattributed bucket", c.countsPerUser)
	t.Run("lists the calls of a user, of the unattributed bucket and in time range", c.listsCalls)
	t.Run("keeps tenants apart: another tenant's environment and agent are 404, own data is visible", c.tenantsApart)
	t.Run("rejects a cursor with an impossible date as 400", c.impossibleCursor)
	t.Run("keeps environments of one tenant apart", c.environmentsApart)
	t.Run("says unavailable, not 0, when identity is missing, and still lists calls", c.identityMissing)
	t.Run("filters conversations by date in both modes", c.conversationDates)
}

// readActions reads a route of the actions of the environment of tenant as cred, requires 200 and the contract, and
// returns the body decoded into a T.
func readActions[T any](t *testing.T, s *harness.Server, cred harness.Credential, tenant harness.Tenant, route, query string) T {
	t.Helper()
	return harness.OK[T](t, harness.Get(t, s, cred, actionsBase(tenant)+route+"?"+query))
}

func (c *actionsSuite) countsPerUser(t *testing.T) {
	resp := harness.Get(t, c.s, c.credA, actionsBase(c.a)+"/users?"+harness.Window)
	users := harness.OK[actionUsersPage](t, resp)
	if users.Unavailable != nil {
		t.Errorf("unavailable %q, want none", *users.Unavailable)
	}
	harness.Equal(t, "users", users.Items, []userTotals{
		{actionTotals{Calls: 3, Failures: 1, RemoteCalls: 2, LocalCalls: 1}, "alice"},
		{actionTotals{Calls: 1, RemoteCalls: 1}, "bob"},
	})
	unattributed := harness.Deref(t, users.Unattributed, "unattributed")
	harness.Equal(t, "unattributed", [4]int{unattributed.Calls, unattributed.Failures, unattributed.RemoteCalls, unattributed.LocalCalls}, [4]int{1, 0, 1, 0})

	// The whole-slice summary on the first page: totals, users and calls per tool.
	summary := harness.Deref(t, users.Summary, "summary")
	totals := summary.Totals
	harness.Equal(t, "summary totals", [4]int{totals.Calls, totals.Failures, totals.RemoteCalls, totals.LocalCalls}, [4]int{5, 1, 4, 1})
	harness.Equal(t, "summary users", summary.Users, 2)
	calls, failures := 0, 0
	for _, tool := range harness.Deref(t, summary.ByTool, "summary byTool") {
		calls, failures = calls+tool.Calls, failures+tool.Failures
	}
	harness.Equal(t, "calls and failures per tool", [2]int{calls, failures}, [2]int{5, 1})
	keys := slices.Sorted(maps.Keys(harness.Decode[struct{ Summary map[string]any }](t, resp).Summary))
	harness.Equal(t, "summary fields", keys, []string{"byTool", "totals", "users"})

	// Nothing is dropped: users + unattributed = every logical call of the environment.
	total := unattributed.Calls
	for _, u := range users.Items {
		total += u.Calls
	}
	all := readActions[actionCallsPage](t, c.s, c.credA, c.a, "/calls", harness.Window+"&limit=100")
	harness.Equal(t, "calls of the environment", [2]int{len(all.Items), total}, [2]int{5, 5})

	// Keyset pagination of users.
	first := readActions[actionUsersPage](t, c.s, c.credA, c.a, "/users", harness.Window+"&limit=1")
	harness.Equal(t, "first page", harness.Pluck(first.Items, func(u userTotals) string { return u.UserRef }), []string{"alice"})
	cursor := harness.Deref(t, first.NextCursor, "nextCursor of the first page")
	second := readActions[actionUsersPage](t, c.s, c.credA, c.a, "/users", harness.Window+"&limit=1&cursor="+url.QueryEscape(cursor))
	harness.Equal(t, "second page", harness.Pluck(second.Items, func(u userTotals) string { return u.UserRef }), []string{"bob"})
	// Only the first page carries the summary.
	if first.Summary == nil {
		t.Error("the first page has no summary")
	}
	if second.Summary != nil {
		t.Errorf("the second page has a summary: %+v", *second.Summary)
	}
	if second.NextCursor != nil {
		t.Errorf("nextCursor of the second page %q, want none", *second.NextCursor)
	}
	harness.Equal(t, "unattributed calls of the second page", harness.Deref(t, second.Unattributed, "unattributed of the second page").Calls, 1)
}

func (c *actionsSuite) listsCalls(t *testing.T) {
	path := actionsBase(c.a) + "/calls?" + harness.Window + "&user=alice"
	r := harness.Get(t, c.s, c.credA, path)
	aliceCalls := harness.OK[actionCallsPage](t, r)
	// Newest first: the local call (hour 3, status ok: it finished with no status set), then the two pairs of hour 0
	// (one per tool).
	harness.Equal(t, "calls of alice", harness.Pluck(aliceCalls.Items, briefOf), []callBrief{
		{"lookup", "ok", false, new("alice")},
		{"send_email", "error", true, new("alice")},
		{"search_docs", "ok", true, new("alice")},
	})
	if len(aliceCalls.Items) != 3 {
		t.Fatalf("%d calls of alice, want 3", len(aliceCalls.Items))
	}
	harness.Equal(t, "sides of the local call", aliceCalls.Items[0].Sides, []string{"client"})
	if aliceCalls.Items[0].ConversationRef == nil {
		t.Error("the local call has no conversation ref")
	}
	harness.Equal(t, "sides of the remote call", aliceCalls.Items[2].Sides, []string{"client", "server"})

	pageOneResp := harness.Get(t, c.s, c.credA, path+"&limit=2")
	pageOne := harness.OK[actionCallsPage](t, pageOneResp)
	cursor := harness.Deref(t, pageOne.NextCursor, "nextCursor of the first page")
	pageTwoResp := harness.Get(t, c.s, c.credA, path+"&limit=2&cursor="+url.QueryEscape(cursor))
	pageTwo := harness.OK[actionCallsPage](t, pageTwoResp)
	// The pages joined are the whole list, row by row.
	rows := func(r harness.Resp) []map[string]any {
		return harness.Decode[struct{ Items []map[string]any }](t, r).Items
	}
	harness.Equal(t, "the pages joined", append(rows(pageOneResp), rows(pageTwoResp)...), rows(r))
	if pageTwo.NextCursor != nil {
		t.Errorf("nextCursor of the second page %q, want none", *pageTwo.NextCursor)
	}

	none := readActions[actionCallsPage](t, c.s, c.credA, c.a, "/calls", harness.Window+"&unattributed=true")
	harness.Equal(t, "unattributed calls", harness.Pluck(none.Items, toolUserOf), []toolAndUser{{"search_docs", nil}})

	// `from` is inclusive and `to` exclusive on the arrival of the span: hours 1 and 2 only.
	from, to := harness.ISOText(time.UnixMilli(actionT0+actionHour)), harness.ISOText(time.UnixMilli(actionT0+3*actionHour))
	ranged := readActions[actionUsersPage](t, c.s, c.credA, c.a, "/users", "from="+from+"&to="+to)
	harness.Equal(t, "users in range", harness.Pluck(ranged.Items, userCalls), [][2]any{{"bob", 1}})
	harness.Equal(t, "unattributed calls in range", harness.Deref(t, ranged.Unattributed, "unattributed").Calls, 1)

	harness.Get(t, c.s, c.credA, path+"&unattributed=true").RequireStatus(t, http.StatusBadRequest)
}

func (c *actionsSuite) tenantsApart(t *testing.T) {
	// B sees only its own data.
	own := readActions[actionUsersPage](t, c.s, c.credB, c.b, "/users", harness.Window)
	harness.Equal(t, "users of B", harness.Pluck(own.Items, userCalls), [][2]any{{"mallory", 1}})
	// The other tenant's environment id gives the same 404 as one that does not exist.
	for _, route := range []string{"users", "calls"} {
		harness.Get(t, c.s, c.credB, actionsBase(c.a)+"/"+route+"?"+harness.Window).RequireStatus(t, http.StatusNotFound)
		harness.Get(t, c.s, c.credA, actionsBase(c.b)+"/"+route+"?"+harness.Window).RequireStatus(t, http.StatusNotFound)
	}
	// An agent of another tenant is a 404, not an empty page.
	agentOfB := harness.First(t, harness.Rows[string](t, `select coalesce(agent_name, agent_key) as id from span
		where environment_id = $1 and turn_kind = 'agent' and coalesce(agent_name, agent_key) is not null limit 1`, c.b.EnvironmentID), "an agent of B")
	for _, route := range []string{"users", "calls"} {
		harness.Get(t, c.s, c.credA, actionsBase(c.a)+"/"+route+"?"+harness.Window+"&agent="+url.QueryEscape(agentOfB)).RequireStatus(t, http.StatusNotFound)
	}
}

func (c *actionsSuite) impossibleCursor(t *testing.T) {
	cursor := base64.RawURLEncoding.EncodeToString([]byte(harness.JSON(t, []any{"2026-99-99 99:99:99+00", 1})))
	harness.Get(t, c.s, c.credA, actionsBase(c.a)+"/calls?"+harness.Window+"&cursor="+cursor).RequireStatus(t, http.StatusBadRequest)
}

func (c *actionsSuite) environmentsApart(t *testing.T) {
	users := readActions[actionUsersPage](t, c.s, c.credA, c.a, "/users", harness.Window)
	if slices.ContainsFunc(users.Items, func(u userTotals) bool { return u.UserRef == "carol" }) {
		t.Errorf("the users of the first environment hold carol: %+v", users.Items)
	}
	other := readActions[actionUsersPage](t, c.s, c.credA, c.staging, "/users", harness.Window)
	harness.Equal(t, "users of staging", harness.Pluck(other.Items, userCalls), [][2]any{{"carol", 1}})
	harness.Equal(t, "unattributed calls of staging", harness.Deref(t, other.Unattributed, "unattributed").Calls, 0)
}

func (c *actionsSuite) identityMissing(t *testing.T) {
	users := readActions[actionUsersPage](t, c.s, c.credA, c.anonymous, "/users", harness.Window)
	harness.Equal(t, "users", users.Items, []userTotals{})
	if users.Unattributed != nil {
		t.Errorf("unattributed %+v, want none", *users.Unattributed)
	}
	reason := harness.Deref(t, users.Unavailable, "unavailable")
	for _, word := range []string{"Identity", "session.id"} {
		harness.AssertSubstring(t, "unavailable", &reason, word)
	}
	for _, query := range []string{"user=x", "unattributed=true"} {
		calls := readActions[actionCallsPage](t, c.s, c.credA, c.anonymous, "/calls", harness.Window+"&"+query)
		harness.AssertSubstring(t, "unavailable with "+query, calls.Unavailable, "Identity")
	}
	// Without a user filter the calls only need tools.
	all := readActions[actionCallsPage](t, c.s, c.credA, c.anonymous, "/calls", harness.Window)
	if all.Unavailable != nil {
		t.Errorf("unavailable %q, want none", *all.Unavailable)
	}
	harness.Equal(t, "calls", harness.Pluck(all.Items, toolUserOf), []toolAndUser{{"search_docs", nil}})
}

func (c *actionsSuite) conversationDates(t *testing.T) {
	keys := func(query string) []string {
		r := harness.Get(t, c.s, c.credA, c.a.API()+"/conversations?"+query)
		return harness.Pluck(harness.OK[harness.Page[conversationRow]](t, r).Items, func(row conversationRow) string { return row.Key })
	}
	at := func(ms int64) string { return harness.ISOText(time.UnixMilli(actionT0 + ms)) }
	// Turns last 9 s: a range that starts 5 s in only overlaps the first conversation.
	window := "from=" + at(5_000) + "&to=" + at(actionHour)
	harness.Equal(t, "default mode", keys(window), []string{})
	harness.Equal(t, "started mode", keys(window+"&dateMode=started"), []string{})
	harness.Equal(t, "active mode", keys(window+"&dateMode=active"), []string{"conv-alice"})
	// Started in hours 1 and 2.
	harness.Equal(t, "hours 1 and 2", keys("from="+at(actionHour)+"&to="+at(3*actionHour)), []string{"conv-nobody", "conv-bob"})
	// A filter keeps the keyset: pages of one add up to the whole filtered list.
	first := harness.OK[harness.Page[conversationRow]](t, harness.Get(t, c.s, c.credA,
		c.a.API()+"/conversations?"+harness.Window+"&user=alice&limit=1"))
	harness.Equal(t, "conversations on the first page", len(first.Items), 1)
	if first.NextCursor == nil {
		t.Error("no cursor after the first page of the conversations of alice")
	}
}
