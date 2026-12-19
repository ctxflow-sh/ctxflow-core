//go:build integration

package projection

import (
	"maps"
	"net/http"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

const dedupTrace = "d3d3d3d3d3d3d3d3d3d3d3d3d3d3d3d3"

// dedupSpans is the same turn, two search calls and one mail action, as `ctxflow-otel` emits it. The retrieval span is
// under the server `mcp.tool` span (the shape of the reference fixtures).
func dedupSpans() []harness.SpanSpec {
	identity := func(extra map[string]any) map[string]any {
		attrs := map[string]any{"session.id": "dedup-session", "user.id": "dedup-user"}
		maps.Copy(attrs, extra)
		return attrs
	}
	scope := "ctxflow-otel"
	return []harness.SpanSpec{
		{ID: "c000000000000001", Name: "agent.turn", Scope: scope, Kind: 1, From: 0, To: 10_000, Attrs: identity(map[string]any{
			"gen_ai.operation.name": "invoke_agent", "gen_ai.agent.name": "ctxflow-agent",
			"gen_ai.usage.input_tokens": 100, "gen_ai.usage.output_tokens": 20,
		})},
		{
			ID: "c000000000000002", Parent: "c000000000000001", Name: "agent.tool_call", Scope: scope, Kind: 1, From: 1_000, To: 4_000,
			Attrs: identity(map[string]any{"gen_ai.operation.name": "execute_tool", "gen_ai.tool.name": "search_docs", "ctxflow.tool.status": "OK"}),
		},
		{
			ID: "c000000000000003", Parent: "c000000000000002", Name: "mcp.tool search_docs", Scope: scope, Kind: 2, From: 1_200, To: 3_800,
			Attrs: map[string]any{"mcp.method.name": "tools/call", "gen_ai.tool.name": "search_docs"},
		},
		{ID: "c000000000000006", Parent: "c000000000000003", Name: "retrieval", Scope: scope, Kind: 1, From: 1_300, To: 3_700, Attrs: map[string]any{
			"retrieval.documents.0.document.id": "chunk-a", "retrieval.documents.0.document.score": 0.9,
			"retrieval.documents.1.document.id": "chunk-b", "retrieval.documents.1.document.score": 0.7,
		}},
		{
			ID: "c000000000000004", Parent: "c000000000000001", Name: "agent.tool_call", Scope: scope, Kind: 1, From: 5_000, To: 7_000,
			Attrs: identity(map[string]any{"gen_ai.operation.name": "execute_tool", "gen_ai.tool.name": "send_email", "ctxflow.tool.status": "OK"}),
		},
		{
			ID: "c000000000000005", Parent: "c000000000000004", Name: "mcp.tool send_email", Scope: scope, Kind: 2, From: 5_200, To: 6_800,
			Attrs: map[string]any{"mcp.method.name": "tools/call", "gen_ai.tool.name": "send_email"},
		},
	}
}

// callSummary is a tool call of a turn as the rebuild test compares it.
type callSummary struct {
	Tool, Side string
}

type itemSummary struct {
	Tool, Side, Ref string
	Rank            int
}

func TestSpanReadAfterRebuild(t *testing.T) {
	r := rebuildSuite{harness.StartServer(t)}
	t.Run("the read after a rebuild from the ledger (POST /v1/traces)", func(t *testing.T) {
		t.Run("a rebuild from the ledger (span rows dropped, then ctxflow span rebuild) reads the same as the incremental ingest",
			r.readsTheSame)
	})
}

// callsAndItems lists the calls and the items of turns, as the compare of the two builds reads them.
func callsAndItems(turns []harness.TurnDetail) (calls []callSummary, items []itemSummary) {
	for _, turn := range turns {
		for _, c := range turn.ToolCalls {
			calls = append(calls, callSummary{c.ToolName, c.Side})
			for _, i := range c.ContextItems {
				items = append(items, itemSummary{c.ToolName, c.Side, i.Ref, i.Rank})
			}
		}
	}
	sortBy(calls, func(c callSummary) string { return c.Tool + "/" + c.Side })
	return calls, items
}

// rebuildSuite is the server of the rebuild tests.
type rebuildSuite struct{ s *harness.Server }

func (r rebuildSuite) readsTheSame(t *testing.T) {
	s := r.s
	got := harness.IngestTrace(t, s, "dedup", dedupTrace, dedupSpans(), "dedup-agent")
	cred := harness.Credential{Cookie: got.Cookie}
	base := "/api/v1/environments/" + got.Tenant.EnvironmentID

	turns := harness.TraceTurns[harness.TurnDetail](t, s, cred, got.Tenant, dedupTrace)
	if len(turns) != 1 {
		t.Fatalf("%d turns, want 1", len(turns))
	}
	harness.Equal(t, "turn", [3]any{turns[0].Span.SpanRef, derefInt(turns[0].TokensIn), derefInt(turns[0].TokensOut)},
		[3]any{harness.StableRef(got.Tenant.EnvironmentID, dedupTrace, "c000000000000001"), 100, 20})

	// A tool call has a client and a server row, paired by `pairId`.
	calls, _ := callsAndItems(turns)
	harness.Equal(t, "calls", calls, []callSummary{{"search_docs", "client"}, {"search_docs", "server"}, {"send_email", "client"}, {"send_email", "server"}})

	// The refs are the ids of the links: a conversation ref hashes the environment and its key, a turn ref is
	// `<trace>-<turn span>`.
	conversations := harness.OK[struct{ Items []struct{ Ref string } }](t, harness.Get(t, s, cred, base+"/conversations?"+harness.Window))
	conversation := harness.First(t, conversations.Items, "conversations")
	harness.Equal(t, "conversation ref", conversation.Ref, harness.StableRef(got.Tenant.EnvironmentID, "dedup-session"))
	listed := harness.OK[struct{ Items []struct{ Ref string } }](t, harness.Get(t, s, cred, base+"/conversations/"+conversation.Ref+"/turns"))
	turnRef := harness.First(t, listed.Items, "turns of the conversation").Ref
	harness.Equal(t, "turn ref", turnRef, dedupTrace+"-c000000000000001")

	// A rebuild from the ledger (the span rows dropped, then `ctxflow span rebuild`) reads the same.
	incremental := snapshot(t, s, cred, got)
	harness.Exec(t, `delete from span where environment_id = $1`, got.Tenant.EnvironmentID)
	harness.Exec(t, `delete from span_rebuild_cursor where environment_id = $1`, got.Tenant.EnvironmentID)
	s.SpanRebuild(t, got.Tenant.EnvironmentID)
	harness.Equal(t, "turns after the rebuild", snapshot(t, s, cred, got), incremental)
	harness.Get(t, s, cred, base+"/turns/"+turnRef).RequireStatus(t, http.StatusOK)
}

// snapshot is the turns of the trace as the API gives them, comparable across two builds: the numeric `id` keys (row
// ids of the database) are left out.
func snapshot(t *testing.T, s *harness.Server, cred harness.Credential, trace harness.IngestedTrace) []any {
	t.Helper()
	turns := harness.TraceTurns[any](t, s, cred, trace.Tenant, trace.TraceID)
	for i, turn := range turns {
		turns[i] = stripIDs(turn)
	}
	return turns
}

// stripIDs removes the keys "id" whose value is a number, at any depth.
func stripIDs(value any) any {
	switch v := value.(type) {
	case map[string]any:
		out := map[string]any{}
		for k, item := range v {
			if _, number := item.(float64); k == "id" && number {
				continue
			}
			out[k] = stripIDs(item)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = stripIDs(item)
		}
		return out
	}
	return value
}
