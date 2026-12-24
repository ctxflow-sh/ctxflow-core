//go:build integration

// Package semconv tests how the server reads the attribute dialects of other instrumentations (OTel GenAI, Vercel AI
// SDK, Langfuse, OpenInference): the model, tokens, tool calls and agent turns it finds in a trace. Written from the
// API spec (go/openapi.json).
package semconv

import (
	"fmt"
	"maps"
	"net/http"
	"strings"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// root is the span id of the root span of the traces of these tests.
const root = "a000000000000001"

// span is the id of the child span n of a trace.
func span(n int) string { return fmt.Sprintf("b%015d", n) }

// agentRef is an agent of the environment as the agents list shows it (AnalyticsAgentRef).
type agentRef struct {
	ID string
}

// turnTool is a tool call of a turn (AnalyticsToolCallBody).
type turnTool struct {
	ToolName string
	Kind     *string
	PairID   *string
	Tool     bool
}

// turn is a turn as the turn detail shows it (AnalyticsTurnDetailBody).
type turn struct {
	Agent *struct {
		ID   string
		Name *string
	}
	TokensIn  *int
	TokensOut *int
	Model     *string
	ToolCalls []turnTool
}

type dialectSuite struct {
	s *harness.Server
}

func TestDialects(t *testing.T) {
	f := &dialectSuite{s: harness.StartServer(t)}
	t.Run("OTel GenAI usage names: maps cache_creation and cache_write input tokens to the cache write column", f.cacheWriteNames)
	t.Run("Vercel AI SDK telemetry: gives the model, the tokens once and the tool call of a generateText with a tool", f.vercelGenerateText)
	t.Run("Vercel AI SDK telemetry: drops the prompt, the answer and the tool arguments of an ai.* span before the ledger", f.vercelContent)
	t.Run("Vercel AI SDK telemetry: reads the conversation and the end user from sessionId/userId, ctxflow_* and langfuse_* metadata, and from no other key", f.vercelIdentifiers)
	t.Run("MLflow trace tags: read the conversation and the end user from the ctxflow_* tags, and from no other tag", f.mlflowIdentifiers)
	t.Run("Langfuse observations: names a tool and an agent by the span name, only for those observation types", f.langfuseNames)
	t.Run("OTel GenAI workflow invocation: the turn is the invoke_agent child, named by its agent name, never by the workflow name", f.workflowName)
	t.Run("OTel GenAI workflow invocation without an agent span: no agent turn", f.workflowOnly)
	t.Run("agent nodes below a chain span of an agent turn: is one turn, an agent span another agent contains in time is no turn of its own", f.agentNodes)
	t.Run("a child agent span whose interval contains its parent agent: is a sub-agent, one turn on the root agent, for the labels and the SQL readers", f.lateChild)
	t.Run("conversation counts by agent: count only the conversations where the agent is a turn, not a sub-agent", f.mixedAgentCounts)
	t.Run("an agent span with only a service name: the turn has no agent and the agent list does not show the service", f.serviceNameIsNoAgent)
	t.Run("an agent span with a declared agent id and no name: the agent is that id", f.declaredAgentID)
	t.Run("an agent span with gen_ai.agent.name: the agent is that name, whatever the service name", f.declaredAgentName)
	t.Run("a parent cycle between agent spans: ends the walk, no agent turn in SQL, one fallback turn in the labels", f.parentCycle)
}

// readTurn reads the one turn of an ingested trace, as the API shows it.
func (f *dialectSuite) readTurn(t *testing.T, read harness.IngestedTrace) turn {
	t.Helper()
	cred := harness.Credential{Cookie: read.Cookie}
	type traceDetail struct {
		Links struct{ Turns []struct{ Ref string } }
	}
	detail := harness.OK[traceDetail](t, harness.Get(t, f.s, cred, read.Tenant.API()+"/traces/"+harness.StableRef(read.Tenant.EnvironmentID, read.TraceID)))
	if len(detail.Links.Turns) != 1 {
		t.Fatalf("trace %s has %d turns, want 1", read.TraceID, len(detail.Links.Turns))
	}
	return harness.OK[turn](t, harness.Get(t, f.s, cred, read.Tenant.API()+"/turns/"+detail.Links.Turns[0].Ref))
}

// agentIDs lists the ids of the agents of the environment.
func (f *dialectSuite) agentIDs(t *testing.T, cookie, environmentID string) []string {
	t.Helper()
	path := "/api/v1/environments/" + environmentID + "/agents?" + harness.Window
	ids := []string{}
	for _, a := range harness.OK[[]agentRef](t, harness.Get(t, f.s, harness.Credential{Cookie: cookie}, path)) {
		ids = append(ids, a.ID)
	}
	return ids
}

// llmColumns is a span with the cache token columns of the LLM spans of an environment.
type llmColumns struct {
	SpanID     string  `db:"span_id"`
	CacheRead  *string `db:"cache_read"`
	CacheWrite *string `db:"cache_write"`
}

// llmSpans reads the LLM spans of an environment, by span id.
func llmSpans(t *testing.T, environmentID string) []llmColumns {
	t.Helper()
	return harness.Rows[llmColumns](t, `select span_id, llm_tokens_cache_read::text as cache_read, llm_tokens_cache_write::text as cache_write
		from span where environment_id = $1 and llm_operation is not null order by span_id`, environmentID)
}

// agentSpec is an invoke_agent span of the GenAI conventions.
func agentSpec(id, parent, name string, from, to int, extra map[string]any) harness.SpanSpec {
	attrs := map[string]any{"gen_ai.operation.name": "invoke_agent", "gen_ai.agent.name": name}
	maps.Copy(attrs, extra)
	return harness.SpanSpec{ID: id, Parent: parent, Name: "invoke_agent " + name, Scope: "genai", From: from, To: to, Attrs: attrs}
}

func (f *dialectSuite) cacheWriteNames(t *testing.T) {
	llm := func(id, usage string) harness.SpanSpec {
		return harness.SpanSpec{
			ID: id, Parent: root, Name: "chat gpt-4o", Scope: "genai", From: 100, To: 900,
			Attrs: map[string]any{
				"gen_ai.operation.name": "chat", "gen_ai.request.model": "gpt-4o",
				"gen_ai.usage.input_tokens": 50, usage: 7,
			},
		}
	}
	read := harness.IngestTrace(t, f.s, "dialect-cache-write", "c1c1c1c1c1c1c1c1c1c1c1c1c1c1c1c1", []harness.SpanSpec{
		{ID: root, Name: "invoke_agent", Scope: "genai", From: 0, To: 1000, Attrs: map[string]any{
			"gen_ai.operation.name": "invoke_agent", "gen_ai.agent.name": "cache-agent",
		}},
		llm(span(1), "gen_ai.usage.cache_creation.input_tokens"),
		llm(span(2), "gen_ai.usage.cache_write.input_tokens"),
	}, "svc")
	seven := new("7")
	harness.Equal(t, "cache write of the LLM spans", llmSpans(t, read.Tenant.EnvironmentID), []llmColumns{
		{SpanID: span(1), CacheWrite: seven}, {SpanID: span(2), CacheWrite: seven},
	})
}

func (f *dialectSuite) vercelGenerateText(t *testing.T) {
	step := func(id string, from, to int, usage map[string]any) harness.SpanSpec {
		attrs := map[string]any{
			"ai.operationId": "ai.generateText.doGenerate", "ai.model.provider": "openai.chat", "ai.model.id": "gpt-4o",
			"ai.response.model": "gpt-4o-2024-08-06", "ai.response.finishReason": "stop",
		}
		maps.Copy(attrs, usage)
		return harness.SpanSpec{ID: id, Parent: root, Name: "ai.generateText.doGenerate", Scope: "ai", From: from, To: to, Attrs: attrs}
	}
	read := harness.IngestTrace(t, f.s, "dialect-vercel-ai", "c2c2c2c2c2c2c2c2c2c2c2c2c2c2c2c2", []harness.SpanSpec{
		{ID: root, Name: "ai.generateText", Scope: "ai", From: 0, To: 3000, Attrs: map[string]any{
			"ai.operationId": "ai.generateText", "ai.model.provider": "openai.chat", "ai.model.id": "gpt-4o",
			// The outer span reports the total of its steps.
			"ai.usage.inputTokens": 100, "ai.usage.outputTokens": 30,
		}},
		step(span(1), 100, 900, map[string]any{
			"ai.usage.inputTokens": 60, "ai.usage.outputTokens": 10,
			"ai.usage.inputTokenDetails.cacheReadTokens": 20, "ai.usage.inputTokenDetails.cacheWriteTokens": 5,
		}),
		{ID: span(2), Parent: root, Name: "ai.toolCall", Scope: "ai", From: 1000, To: 1500, Attrs: map[string]any{
			"ai.operationId": "ai.toolCall", "ai.toolCall.name": "weather", "ai.toolCall.id": "call_1",
		}},
		// The older names of the usage (before `inputTokens`).
		step(span(3), 1600, 2800, map[string]any{"ai.usage.promptTokens": 40, "ai.usage.completionTokens": 20}),
	}, "ai-app")
	got := f.readTurn(t, read)
	harness.Equal(t, "tokens in", got.TokensIn, new(100))
	harness.Equal(t, "tokens out", got.TokensOut, new(30))
	harness.Equal(t, "model", got.Model, new("gpt-4o-2024-08-06"))
	harness.Equal(t, "tool calls", got.ToolCalls, []turnTool{
		{ToolName: "weather", Kind: new("tool"), PairID: new("call_1"), Tool: true},
	})
	// Only the two model calls are LLM spans: the outer span is not counted again.
	harness.Equal(t, "LLM spans", llmSpans(t, read.Tenant.EnvironmentID), []llmColumns{
		{SpanID: span(1), CacheRead: new("20"), CacheWrite: new("5")},
		{SpanID: span(3)},
	})
}

func (f *dialectSuite) vercelContent(t *testing.T) {
	read := harness.IngestTrace(t, f.s, "dialect-vercel-ai-content", "c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3", []harness.SpanSpec{{
		ID: root, Name: "ai.toolCall", Scope: "ai", From: 0, To: 500, Attrs: map[string]any{
			"ai.operationId": "ai.toolCall", "ai.toolCall.name": "weather", "ai.toolCall.args": `{"city":"secret city"}`,
			"ai.toolCall.result": "secret result", "ai.prompt.messages": "secret prompt", "ai.response.text": "secret answer",
			"ai.response.toolCalls": "secret call", "ai.response.providerMetadata": "secret metadata",
			"ai.settings.stopSequences": "secret stop", "ai.telemetry.metadata.note": "secret note",
		},
	}}, "ai-app")
	ledger := harness.Rows[string](t, `select payload::text from evidence_event where environment_id = $1 and kind = 'span'`,
		read.Tenant.EnvironmentID)
	if len(ledger) != 1 {
		t.Fatalf("ledger has %d span rows, want 1", len(ledger))
	}
	payload := ledger[0]
	if strings.Contains(payload, "secret") {
		t.Errorf("the ledger keeps content of an ai.* span: %s", payload)
	}
	if !strings.Contains(payload, "ai.toolCall.name") {
		t.Errorf("the ledger lost the tool name: %s", payload)
	}
}

func (f *dialectSuite) langfuseNames(t *testing.T) {
	read := harness.IngestTrace(t, f.s, "dialect-langfuse-names", "c4c4c4c4c4c4c4c4c4c4c4c4c4c4c4c4", []harness.SpanSpec{
		{ID: root, Name: "support-bot", Scope: "langfuse-sdk", From: 0, To: 3000, Attrs: map[string]any{"langfuse.observation.type": "agent"}},
		{
			ID: span(1), Parent: root, Name: "lookup_policy", Scope: "langfuse-sdk", From: 100, To: 900,
			Attrs: map[string]any{"langfuse.observation.type": "tool"},
		},
		{ID: span(2), Parent: root, Name: "openai-chat", Scope: "langfuse-sdk", From: 1000, To: 2000, Attrs: map[string]any{
			"langfuse.observation.type":          "generation",
			"langfuse.observation.model.name":    "gpt-4o-mini",
			"langfuse.observation.usage_details": `{"prompt_tokens":128,"completion_tokens":20}`,
		}},
		{
			ID: span(3), Parent: root, Name: "not-a-tool-name", Scope: "langfuse-sdk", From: 2100, To: 2200,
			Attrs: map[string]any{"langfuse.observation.type": "span"},
		},
	}, "langfuse-app")
	got := f.readTurn(t, read)
	harness.Equal(t, "agent", agentName(t, got), "support-bot")
	harness.Equal(t, "tool names", toolNames(got), []string{"lookup_policy"})
	assertUsage(t, got, 128, 20, "gpt-4o-mini")
}

// agentName is the name of the agent of a turn; the test fails when the turn has none.
func agentName(t *testing.T, got turn) string {
	t.Helper()
	if got.Agent == nil {
		t.Fatal("the turn has no agent")
	}
	return harness.Deref(t, got.Agent.Name, "agent name")
}

// toolNames lists the tool names of a turn.
func toolNames(got turn) []string {
	names := []string{}
	for _, c := range got.ToolCalls {
		names = append(names, c.ToolName)
	}
	return names
}

// assertUsage checks the tokens and the model of a turn.
func assertUsage(t *testing.T, got turn, in, out int, model string) {
	t.Helper()
	harness.Equal(t, "tokens in", got.TokensIn, &in)
	harness.Equal(t, "tokens out", got.TokensOut, &out)
	harness.Equal(t, "model", got.Model, &model)
}

func (f *dialectSuite) workflowName(t *testing.T) {
	read := harness.IngestTrace(t, f.s, "dialect-workflow-name", "c5c5c5c5c5c5c5c5c5c5c5c5c5c5c5c5", []harness.SpanSpec{
		{ID: root, Name: "invoke_workflow support_bot", Scope: "adk", From: 0, To: 3000, Attrs: map[string]any{
			"gen_ai.operation.name": "invoke_workflow", "gen_ai.workflow.name": "support_bot", "gen_ai.conversation.id": "adk-conversation",
		}},
		{ID: span(1), Parent: root, Name: "invoke_agent inner_agent", Scope: "adk", From: 100, To: 2900, Attrs: map[string]any{
			"gen_ai.operation.name": "invoke_agent", "gen_ai.agent.name": "inner_agent",
		}},
	}, "adk-app")
	got := f.readTurn(t, read)
	harness.Equal(t, "agent", agentName(t, got), "inner_agent")
	harness.Equal(t, "agents", f.agentIDs(t, read.Cookie, read.Tenant.EnvironmentID), []string{"inner_agent"})
}

func (f *dialectSuite) workflowOnly(t *testing.T) {
	read := harness.IngestTrace(t, f.s, "dialect-workflow-only", "c5c5c5c5c5c5c5c5c5c5c5c5c5c5c5c6", []harness.SpanSpec{
		{ID: root, Name: "invoke_workflow support_bot", Scope: "adk", From: 0, To: 3000, Attrs: map[string]any{
			"gen_ai.operation.name": "invoke_workflow", "gen_ai.workflow.name": "support_bot",
		}},
		{ID: span(1), Parent: root, Name: "chat gpt-4o", Scope: "adk", From: 100, To: 2900, Attrs: map[string]any{
			"gen_ai.operation.name": "chat", "gen_ai.request.model": "gpt-4o",
		}},
	}, "adk-app")
	// The workflow is no agent: the usual fallback turn has no agent and the environment lists none.
	if got := f.readTurn(t, read); got.Agent != nil {
		t.Errorf("the turn of a workflow-only trace has agent %v, want none", got.Agent)
	}
	harness.Equal(t, "agents", f.agentIDs(t, read.Cookie, read.Tenant.EnvironmentID), []string{})
}

func (f *dialectSuite) agentNodes(t *testing.T) {
	const instrumentation = "openinference.instrumentation.langchain"
	// node is an agent node of the chain span and its model call.
	node := func(id string, from, to, tokensIn, tokensOut int) []harness.SpanSpec {
		return []harness.SpanSpec{
			{
				ID: id, Parent: span(1), Name: "agent", Scope: instrumentation, From: from, To: to,
				Attrs: map[string]any{"openinference.span.kind": "AGENT"},
			},
			{ID: id[:15] + "9", Parent: id, Name: "ChatOpenAI", Scope: instrumentation, From: from + 10, To: to - 10, Attrs: map[string]any{
				"openinference.span.kind": "LLM", "llm.model_name": "gpt-4o-mini",
				"llm.token_count.prompt": tokensIn, "llm.token_count.completion": tokensOut,
			}},
		}
	}
	spans := []harness.SpanSpec{
		{ID: root, Name: "invoke_agent support-bot", Scope: "ctxflow", From: 0, To: 4000, Attrs: map[string]any{
			"gen_ai.operation.name": "invoke_agent", "gen_ai.agent.name": "support-bot",
		}},
		{
			ID: span(1), Parent: root, Name: "support-bot", Scope: instrumentation, From: 50, To: 3900,
			Attrs: map[string]any{"openinference.span.kind": "CHAIN"},
		},
	}
	spans = append(spans, node("b000000000000010", 100, 1000, 40, 9)...)
	spans = append(spans, harness.SpanSpec{
		ID: "b000000000000020", Parent: span(1), Name: "lookup_policy", Scope: instrumentation,
		From: 1100, To: 1900, Attrs: map[string]any{"openinference.span.kind": "TOOL", "tool.name": "lookup_policy"},
	})
	spans = append(spans, node("b000000000000030", 2000, 3000, 88, 11)...)
	read := harness.IngestTrace(t, f.s, "dialect-agent-nodes", "c6c6c6c6c6c6c6c6c6c6c6c6c6c6c6c6", spans, "langgraph-app")
	got := f.readTurn(t, read)
	harness.Equal(t, "agent", agentName(t, got), "support-bot")
	assertUsage(t, got, 128, 20, "gpt-4o-mini")
	harness.Equal(t, "tool names", toolNames(got), []string{"lookup_policy"})
	// The SQL readers agree: the nodes are no agent turn, so the environment lists one agent.
	harness.Equal(t, "agents", f.agentIDs(t, read.Cookie, read.Tenant.EnvironmentID), []string{"support-bot"})
}

func (f *dialectSuite) lateChild(t *testing.T) {
	read := harness.IngestTrace(t, f.s, "dialect-late-child", "c7c7c7c7c7c7c7c7c7c7c7c7c7c7c7c7", []harness.SpanSpec{
		agentSpec(root, "", "outer", 0, 1000, nil),
		// The child starts before and ends after the root (clock skew): the clocks must not matter.
		agentSpec(span(1), root, "inner", -10, 1070, nil),
	}, "late-app")
	harness.Equal(t, "agent", agentName(t, f.readTurn(t, read)), "outer")
	harness.Equal(t, "agents", f.agentIDs(t, read.Cookie, read.Tenant.EnvironmentID), []string{"outer"})
}

func (f *dialectSuite) mixedAgentCounts(t *testing.T) {
	tenant, cookie := harness.SeedOwnedTenant(t, "dialect-mixed-agent")
	// Conversation A: x is the turn. Conversation B: x runs only below the agent boss.
	harness.IngestOK(t, f.s, tenant.Secret, harness.SpansBody("d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1", []harness.SpanSpec{
		agentSpec(root, "", "x", 0, 1000, map[string]any{"gen_ai.conversation.id": "conv-a"}),
	}, "mixed-app"))
	harness.IngestOK(t, f.s, tenant.Secret, harness.SpansBody("d2d2d2d2d2d2d2d2d2d2d2d2d2d2d2d2", []harness.SpanSpec{
		agentSpec(root, "", "boss", 0, 1000, map[string]any{"gen_ai.conversation.id": "conv-b"}),
		agentSpec(span(1), root, "x", 0, 1000, nil),
	}, "mixed-app"))
	path := tenant.API() + "/conversations/issue-counts?" + harness.Window + "&agent=x"
	counts := harness.OK[struct{ Conversations int }](t, harness.API(t, f.s, harness.Credential{Cookie: cookie}, http.MethodGet, path, nil))
	harness.Equal(t, "conversations of the agent", counts.Conversations, 1)
}

func (f *dialectSuite) parentCycle(t *testing.T) {
	read := harness.IngestTrace(t, f.s, "dialect-parent-cycle", "e1e1e1e1e1e1e1e1e1e1e1e1e1e1e1e1", []harness.SpanSpec{
		agentSpec("a000000000000001", "b000000000000001", "ping", 0, 1000, nil),
		agentSpec("b000000000000001", "a000000000000001", "pong", 0, 1000, nil),
		agentSpec("c000000000000001", "c000000000000001", "self", 0, 1000, nil),
	}, "svc")
	f.readTurn(t, read)
	harness.Equal(t, "agents", f.agentIDs(t, read.Cookie, read.Tenant.EnvironmentID), []string{})
}

// conversationRow is a conversation of the list (AnalyticsConversationSummaryBody).
type conversationRow struct {
	Key          *string
	PrincipalRef *string
}

// identifierCase is one pair of identifier keys sent on the root span of a trace, and whether the pair gives a conversation
// and an end user.
type identifierCase struct {
	name          string
	session, user string
	conversation  bool
}

// assertIdentifiers ingests a one-span trace per case with the root attributes from root, and checks the span columns, the
// conversation list and the end-user search against the case.
func (f *dialectSuite) assertIdentifiers(t *testing.T, label, service string, root func(session, user string) []harness.SpanSpec, cases []identifierCase) {
	for i, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			const conv, user = "id-conv-1", "id-user-1"
			read := harness.IngestTrace(t, f.s, fmt.Sprintf("%s-%d", label, i), "c5c5c5c5c5c5c5c5c5c5c5c5c5c5c5c5",
				root(c.session+"="+conv, c.user+"="+user), service)
			cred := harness.Credential{Cookie: read.Cookie}
			conversations := harness.OK[harness.Page[conversationRow]](t,
				harness.Get(t, f.s, cred, read.Tenant.API()+"/conversations?"+harness.Window+"&limit=100")).Items
			search := harness.OK[struct{ Rows []struct{ Traces, Spans int } }](t, harness.API(t, f.s, cred, http.MethodPost,
				harness.ProjectsPath+"/"+read.Tenant.ProjectID+"/end-users/search", map[string]any{"userId": user})).Rows
			type mapped struct {
				EndUser *string `db:"end_user_ref"`
				Key     *string `db:"conversation_key"`
			}
			spans := harness.Rows[mapped](t, `select end_user_ref, conversation_key from span where environment_id = $1 order by span_id`,
				read.Tenant.EnvironmentID)
			if !c.conversation {
				harness.Equal(t, "span end user and conversation", spans[:1], []mapped{{}})
				harness.Equal(t, "end-user search rows", len(search), 0)
				for _, row := range conversations {
					if row.Key != nil && *row.Key == conv {
						t.Errorf("a conversation is listed under %q, which no key gives", conv)
					}
				}
				return
			}
			harness.Equal(t, "span end user and conversation", spans[:1], []mapped{{EndUser: new(user), Key: new(conv)}})
			harness.Equal(t, "conversations", conversations, []conversationRow{{Key: new(conv), PrincipalRef: new(user)}})
			harness.Equal(t, "end-user search rows", search, []struct{ Traces, Spans int }{{Traces: 1, Spans: len(spans)}})
		})
	}
}

// vercelIdentifiers: the pairs of the compat table give the conversation and the end user; the keys that were removed
// give neither.
func (f *dialectSuite) vercelIdentifiers(t *testing.T) {
	const prefix = "ai.telemetry.metadata."
	spans := func(session, user string) []harness.SpanSpec {
		return []harness.SpanSpec{
			{
				ID: root, Name: "ai.generateText", Scope: "ai", From: 0, To: 3000,
				Attrs: identifierAttrs(map[string]any{"ai.operationId": "ai.generateText", "ai.model.provider": "openai.chat", "ai.model.id": "gpt-4o"}, session, user),
			},
			{ID: span(1), Parent: root, Name: "ai.generateText.doGenerate", Scope: "ai", From: 100, To: 900, Attrs: map[string]any{
				"ai.operationId": "ai.generateText.doGenerate", "ai.model.provider": "openai.chat", "ai.model.id": "gpt-4o",
			}},
		}
	}
	f.assertIdentifiers(t, "dialect-vercel-ids", "ai-app", spans, []identifierCase{
		{"sessionId and userId (AC-3)", prefix + "sessionId", prefix + "userId", true},
		{"ctxflow_conversation_id and ctxflow_end_user_id (AC-1)", prefix + "ctxflow_conversation_id", prefix + "ctxflow_end_user_id", true},
		{"langfuse_session_id and langfuse_user_id (AC-2)", prefix + "langfuse_session_id", prefix + "langfuse_user_id", true},
		{"threadId and the context settings (AC-4)", prefix + "threadId", "ai.settings.context.userId", false},
		{"the context settings session (AC-4)", "ai.settings.context.sessionId", prefix + "threadId", false},
	})
}

// mlflowIdentifiers: the ctxflow trace tags of an MLflow root span give the conversation and the end user; any other tag
// name gives nothing.
func (f *dialectSuite) mlflowIdentifiers(t *testing.T) {
	const prefix = "mlflow.traceTag."
	spans := func(session, user string) []harness.SpanSpec {
		return []harness.SpanSpec{{
			ID: root, Name: "work", Scope: "mlflow", From: 0, To: 1000,
			Attrs: identifierAttrs(map[string]any{"mlflow.spanType": "AGENT"}, session, user),
		}}
	}
	f.assertIdentifiers(t, "dialect-mlflow-ids", "mlflow-app", spans, []identifierCase{
		{"ctxflow_conversation_id and ctxflow_end_user_id tags (AC-7)", prefix + "ctxflow_conversation_id", prefix + "ctxflow_end_user_id", true},
		{"session.id and user.id tags (AC-7)", prefix + "session.id", prefix + "user.id", false},
	})
}

// identifierAttrs adds the attributes "key=value" of session and user to base.
func identifierAttrs(base map[string]any, session, user string) map[string]any {
	out := map[string]any{}
	maps.Copy(out, base)
	for _, kv := range []string{session, user} {
		k, v, _ := strings.Cut(kv, "=")
		out[k] = v
	}
	return out
}

// serviceNameIsNoAgent: AC-1. service.name is the process, not a declared agent.
func (f *dialectSuite) serviceNameIsNoAgent(t *testing.T) {
	read := harness.IngestTrace(t, f.s, "dialect-service-no-agent", "c7c7c7c7c7c7c7c7c7c7c7c7c7c7c7c1", []harness.SpanSpec{
		{ID: root, Name: "invoke_agent", Scope: "genai", From: 0, To: 1000, Attrs: map[string]any{
			"gen_ai.operation.name": "invoke_agent",
		}},
	}, "api")
	if got := f.readTurn(t, read); got.Agent != nil {
		t.Errorf("AC-1: the turn has agent %+v, want none", got.Agent)
	}
	harness.Equal(t, "AC-1 agents", f.agentIDs(t, read.Cookie, read.Tenant.EnvironmentID), []string{})
}

// declaredAgentID: AC-2. ctxflow.agent.id alone names the agent by its id.
func (f *dialectSuite) declaredAgentID(t *testing.T) {
	read := harness.IngestTrace(t, f.s, "dialect-declared-agent-id", "c7c7c7c7c7c7c7c7c7c7c7c7c7c7c7c2", []harness.SpanSpec{
		{ID: root, Name: "invoke_agent", Scope: "genai", From: 0, To: 1000, Attrs: map[string]any{
			"gen_ai.operation.name": "invoke_agent", "ctxflow.agent.id": "agent-7",
		}},
	}, "api")
	got := f.readTurn(t, read)
	if got.Agent == nil {
		t.Fatal("AC-2: the turn has no agent")
	}
	harness.Equal(t, "AC-2 agent id", got.Agent.ID, "agent-7")
	harness.Equal(t, "AC-2 agents", f.agentIDs(t, read.Cookie, read.Tenant.EnvironmentID), []string{"agent-7"})
}

// declaredAgentName: AC-3. A declared agent name is unchanged by the service name.
func (f *dialectSuite) declaredAgentName(t *testing.T) {
	read := harness.IngestTrace(t, f.s, "dialect-declared-agent-name", "c7c7c7c7c7c7c7c7c7c7c7c7c7c7c7c3", []harness.SpanSpec{
		agentSpec(root, "", "weather_agent", 0, 1000, nil),
	}, "api")
	harness.Equal(t, "AC-3 agent", agentName(t, f.readTurn(t, read)), "weather_agent")
	harness.Equal(t, "AC-3 agents", f.agentIDs(t, read.Cookie, read.Tenant.EnvironmentID), []string{"weather_agent"})
}
