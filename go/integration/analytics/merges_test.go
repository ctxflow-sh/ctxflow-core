//go:build integration

package analytics

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

const (
	mergeService    = "merge-agent"
	llamaIndexScope = "openinference.instrumentation.llama_index"
)

// turnOf ingests one trace and reads its turn through the API.
func turnOf(t *testing.T, s *harness.Server, label, traceID string, spans []harness.SpanSpec) harness.TurnDetail {
	t.Helper()
	return harness.IngestTrace(t, s, label, traceID, spans, mergeService).Turn(t, s)
}

// mergeTurn is the span of the agent turn that the other spans of these tests hang from.
func mergeTurn(to int) harness.SpanSpec {
	return harness.SpanSpec{
		ID: "a000000000000001", Name: "invoke_agent", Scope: "agent", To: to,
		Attrs: map[string]any{"session.id": "merge-session", "gen_ai.operation.name": "invoke_agent", "gen_ai.agent.name": "merge-agent"},
	}
}

// docs are the attributes of a retrieval that returned the chunks ids, each with the source src-<id>.
func docs(ids ...string) map[string]any {
	attrs := map[string]any{}
	for i, id := range ids {
		attrs[fmt.Sprintf("retrieval.documents.%d.document.id", i)] = id
		attrs[fmt.Sprintf("retrieval.documents.%d.document.metadata", i)] = fmt.Sprintf(`{"ctxflow.source_id":%q}`, "src-"+id)
	}
	return attrs
}

// withAttrs returns the attributes of base with the extra ones.
func withAttrs(base map[string]any, extra ...map[string]any) map[string]any {
	out := map[string]any{}
	for _, m := range append([]map[string]any{base}, extra...) {
		maps.Copy(out, m)
	}
	return out
}

// retrievalTwins are an OpenInference retriever span and a GenAI execute_tool span: two instrumentations of one call.
func retrievalTwins(suffix, callID string, from int) []harness.SpanSpec {
	return []harness.SpanSpec{
		{
			ID: "b0000000000000" + suffix, Parent: "a000000000000001", Name: "retriever", Scope: llamaIndexScope, From: from, To: from + 800,
			Attrs: withAttrs(map[string]any{"openinference.span.kind": "RETRIEVER", "gen_ai.tool.call.id": callID}, docs("chunk-"+suffix)),
		},
		{
			ID: "c0000000000000" + suffix, Parent: "a000000000000001", Name: "execute_tool search", Scope: "genai", From: from + 50, To: from + 750,
			Attrs: withAttrs(map[string]any{
				"gen_ai.operation.name": "execute_tool", "gen_ai.tool.name": "search", "gen_ai.tool.call.id": callID,
			}, docs("chunk-"+suffix)),
		},
	}
}

// callKeys lists the distinct call keys of the tool calls, sorted.
func callKeys(turn harness.TurnDetail) []string {
	keys := make([]string, len(turn.ToolCalls))
	for i, c := range turn.ToolCalls {
		keys[i] = c.CallKey
	}
	return slices.Compact(slices.Sorted(slices.Values(keys)))
}

type mergeSuite struct {
	s *harness.Server
}

// mergeCase is a case of the tool call merges, and mergeGroup the describe block that holds it.
type (
	mergeCase struct {
		name string
		run  func(*testing.T)
	}
	mergeGroup struct {
		title string
		cases []mergeCase
	}
)

func TestToolCallMerges(t *testing.T) {
	m := &mergeSuite{s: harness.StartServer(t)}
	groups := []mergeGroup{
		{"one call is one call; two calls are two calls", []mergeCase{
			{"pairs OpenInference retriever twins by gen_ai.tool.call.id", m.pairsTwins},
			{"keeps a nested tool call with the same name and another id as its own call", m.keepsNested},
		}},
		{"a LlamaIndex agent whose tool retrieves", []mergeCase{
			{"keeps the retrievals of the tool in the call of the tool", m.keepsRetrievals},
			{"lists a tool that retrieves as a tool and its chunks as documents", m.listsToolAsTool},
			{"lists a bare retrieval with no tool as documents only", m.listsBareRetrieval},
			{"names the agent only when a span declares it", m.namesAgent},
		}},
		{"a GenAI execute_tool span that wraps an MCP request", []mergeCase{{"is one call with the MCP client and server rows", m.mcpWrap}}},
		{"the status of a finished turn and tool call", []mergeCase{{"reads ok when the span left its status unset, and error when it failed", m.status}}},
	}
	for _, g := range groups {
		t.Run(g.title, func(t *testing.T) {
			for _, c := range g.cases {
				t.Run(c.name, c.run)
			}
		})
	}
}

func (m *mergeSuite) pairsTwins(t *testing.T) {
	same := turnOf(t, m.s, "merge-oi-same", "e1e1e1e1e1e1e1e1e1e1e1e1e1e1e1e1", append([]harness.SpanSpec{mergeTurn(5000)}, retrievalTwins("01", "call-1", 100)...))
	harness.Equal(t, "call keys of the twins", callKeys(same), []string{"pair:call-1"})
	pairs := make([]string, len(same.ToolCalls))
	for i, c := range same.ToolCalls {
		pairs[i] = c.PairID
	}
	harness.Equal(t, "pair ids of the twins", pairs, []string{"call-1", "call-1"})

	spans := append([]harness.SpanSpec{mergeTurn(5000)}, retrievalTwins("01", "call-1", 100)...)
	distinct := turnOf(t, m.s, "merge-oi-diff", "e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2", append(spans, retrievalTwins("02", "call-2", 1000)...))
	harness.Equal(t, "call keys of two calls", callKeys(distinct), []string{"pair:call-1", "pair:call-2"})
}

func (m *mergeSuite) keepsNested(t *testing.T) {
	ask := func(id, parent, callID string, from, to int) harness.SpanSpec {
		return harness.SpanSpec{
			ID: id, Parent: parent, Name: "execute_tool ask", Scope: "genai", From: from, To: to,
			Attrs: map[string]any{"gen_ai.operation.name": "execute_tool", "gen_ai.tool.name": "ask", "gen_ai.tool.call.id": callID},
		}
	}
	turn := turnOf(t, m.s, "merge-nested", "e3e3e3e3e3e3e3e3e3e3e3e3e3e3e3e3", []harness.SpanSpec{
		mergeTurn(5000),
		ask("d000000000000001", "a000000000000001", "ask-outer", 100, 4000),
		ask("d000000000000002", "d000000000000001", "ask-inner", 200, 3000),
	})
	rows := make([]string, len(turn.ToolCalls))
	for i, c := range turn.ToolCalls {
		rows[i] = fmt.Sprintf("%s %s %s", c.ID, c.PairID, c.CallKey)
	}
	slices.Sort(rows)
	harness.Equal(t, "calls [id, pairId, callKey]", rows, []string{
		"d000000000000001 ask-outer pair:ask-outer", "d000000000000002 ask-inner pair:ask-inner",
	})
}

// llamaIndexTurn is the spans of a LlamaIndex FunctionAgent turn whose tool retrieves, as OpenInference emits them.
func llamaIndexTurn() []harness.SpanSpec {
	base := func(kind string, extra ...map[string]any) map[string]any {
		return withAttrs(map[string]any{"ctxflow.conversation.id": "li-conversation", "openinference.span.kind": kind}, extra...)
	}
	span := func(label int, parent int, name string, from, to int, attrs map[string]any) harness.SpanSpec {
		s := harness.SpanSpec{ID: "a00000000000000" + strconv.Itoa(label), Name: name, Scope: llamaIndexScope, From: from, To: to, Attrs: attrs}
		if parent != 0 {
			s.Parent = "a00000000000000" + strconv.Itoa(parent)
		}
		return s
	}
	return []harness.SpanSpec{
		span(1, 0, "FunctionAgent.run", 0, 5000, base("CHAIN")),
		span(2, 1, "BaseWorkflowAgent.run_agent_step", 100, 1000, base("CHAIN")),
		span(3, 2, "OpenAI.astream_chat", 150, 900, base("LLM", map[string]any{
			"llm.model_name": "gpt-4o-mini", "llm.token_count.prompt": 40, "llm.token_count.completion": 9,
		})),
		span(4, 1, "BaseWorkflowAgent.call_tool", 1100, 2000, base("CHAIN")),
		span(5, 4, "FunctionTool.acall", 1150, 1950, base("TOOL", map[string]any{"tool.name": "lookup_policy"})),
		span(6, 5, "VectorIndexRetriever.aretrieve", 1200, 1900, base("RETRIEVER", docs("chunk-1", "chunk-2"))),
		span(7, 6, "VectorIndexRetriever._aretrieve", 1250, 1850, base("RETRIEVER")),
	}
}

func (m *mergeSuite) keepsRetrievals(t *testing.T) {
	turn := turnOf(t, m.s, "merge-llamaindex", "f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1", llamaIndexTurn())
	// One call: the three rows share its key (the client groups by it), the tool row names it.
	harness.Equal(t, "call keys", callKeys(turn), []string{"span:a000000000000005"})
	var tools []string
	for _, c := range turn.ToolCalls {
		if c.Tool {
			tools = append(tools, c.ToolName)
		}
	}
	harness.Equal(t, "names of the tool rows", tools, []string{"lookup_policy"})
	// The items are on one retrieval row; the retriever it wraps adds no item.
	rows := make([]string, len(turn.ToolCalls))
	for i, c := range turn.ToolCalls {
		rows[i] = fmt.Sprintf("%s %s %d", c.ID, c.Kind, len(c.ContextItems))
	}
	harness.Equal(t, "rows [id, kind, items]", rows, []string{"a000000000000005 tool 0", "a000000000000006 retrieval 2", "a000000000000007 retrieval 0"})
}

// conversations ingests one trace and lists the conversations of its environment.
func (m *mergeSuite) conversations(t *testing.T, label, traceID string, spans []harness.SpanSpec) []conversationRow {
	t.Helper()
	read := harness.IngestTrace(t, m.s, label, traceID, spans, mergeService)
	owner := harness.Credential{Cookie: read.Cookie}
	return harness.GetJSON[struct{ Items []conversationRow }](t, m.s, owner,
		"/api/v1/environments/"+read.Tenant.EnvironmentID+"/conversations?"+harness.Window+"&limit=10").Items
}

func (m *mergeSuite) listsToolAsTool(t *testing.T) {
	list := m.conversations(t, "merge-llamaindex-conv", "f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3", llamaIndexTurn())
	if len(list) != 1 {
		t.Fatalf("%d conversations, want 1: %+v", len(list), list)
	}
	topics := list[0].Topics
	harness.Equal(t, "tools", topics.Tools, []string{"lookup_policy"})
	harness.Equal(t, "counts [tools, documents]", [2]int{topics.ToolCount, topics.DocumentCount}, [2]int{1, 2})
}

func (m *mergeSuite) listsBareRetrieval(t *testing.T) {
	list := m.conversations(t, "merge-bare-retrieval-conv", "f4f4f4f4f4f4f4f4f4f4f4f4f4f4f4f4", []harness.SpanSpec{
		mergeTurn(2000),
		{
			ID: "a000000000000002", Parent: "a000000000000001", Name: "VectorStoreRetriever", Scope: llamaIndexScope, From: 100, To: 900,
			Attrs: withAttrs(map[string]any{"openinference.span.kind": "RETRIEVER"}, docs("chunk-1", "chunk-2")),
		},
	})
	topics := harness.First(t, list, "conversations").Topics
	harness.Equal(t, "tools", topics.Tools, []string{})
	harness.Equal(t, "counts [tools, documents]", [2]int{topics.ToolCount, topics.DocumentCount}, [2]int{0, 2})
}

func (m *mergeSuite) namesAgent(t *testing.T) {
	withName := llamaIndexTurn()
	root := &withName[0]
	root.Attrs = withAttrs(root.Attrs, map[string]any{"openinference.span.kind": "AGENT", "ctxflow.agent.name": "support-bot"})
	named := turnOf(t, m.s, "merge-llamaindex-agent", "f4f4f4f4f4f4f4f4f4f4f4f4f4f4f4f4", withName)
	agent := harness.Deref(t, named.Agent, "agent of the named turn")
	harness.Equal(t, "agent name", harness.Deref(t, agent.Name, "agent name"), "support-bot")
	// The OpenInference LlamaIndex spans carry no agent name: the root is a CHAIN with no name attribute.
	unnamed := turnOf(t, m.s, "merge-llamaindex-noagent", "f5f5f5f5f5f5f5f5f5f5f5f5f5f5f5f5", llamaIndexTurn())
	if unnamed.Agent != nil {
		t.Errorf("a turn with no agent name has the agent %+v", unnamed.Agent)
	}
}

func (m *mergeSuite) mcpWrap(t *testing.T) {
	mcp := map[string]any{"mcp.method.name": "tools/call", "mcp.session.id": "sess", "jsonrpc.request.id": "1"}
	turn := turnOf(t, m.s, "merge-mcp-wrap", "f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2", []harness.SpanSpec{
		mergeTurn(5000),
		{
			ID: "d000000000000001", Parent: "a000000000000001", Name: "execute_tool search", Scope: "genai", From: 100, To: 3000,
			Attrs: map[string]any{"gen_ai.operation.name": "execute_tool", "gen_ai.tool.name": "search", "gen_ai.tool.call.id": "call-x"},
		},
		{ID: "d000000000000002", Parent: "d000000000000001", Name: "tools/call", Scope: "mcp-client", Kind: 3, From: 200, To: 2900, Attrs: mcp},
		{
			ID: "d000000000000003", Parent: "d000000000000002", Name: "tools/call search", Scope: "mcp-server", Kind: 2, From: 300, To: 2800,
			Attrs: withAttrs(mcp, map[string]any{"gen_ai.tool.name": "search"}),
		},
	})
	harness.Equal(t, "call keys", callKeys(turn), []string{"pair:call-x"})
}

func (m *mergeSuite) status(t *testing.T) {
	tool := func(id, name string, status int) harness.SpanSpec {
		return harness.SpanSpec{
			ID: id, Parent: "a000000000000001", Name: "execute_tool " + name, Scope: "genai", From: 100, To: 900, Status: status,
			Attrs: map[string]any{"gen_ai.operation.name": "execute_tool", "gen_ai.tool.name": name, "gen_ai.tool.call.id": name},
		}
	}
	turn := turnOf(t, m.s, "status-unset", "f6f6f6f6f6f6f6f6f6f6f6f6f6f6f6f6", []harness.SpanSpec{
		mergeTurn(5000), tool("d000000000000001", "unsetTool", 0), tool("d000000000000002", "okTool", 1), tool("d000000000000003", "failedTool", 2),
	})
	harness.Equal(t, "turn status", harness.Deref(t, turn.Status, "status of the turn"), "ok")
	statuses := map[string]string{}
	for _, c := range turn.ToolCalls {
		statuses[c.ToolName] = c.Status
	}
	harness.Equal(t, "status of each tool", statuses, map[string]string{"unsetTool": "ok", "okTool": "ok", "failedTool": "error"})
}
