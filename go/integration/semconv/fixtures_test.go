//go:build integration

package semconv

import (
	"bytes"
	"encoding/json"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// fixtureDir is where the captured exports of the instrumentation libraries are, relative to the repository root. Each
// file is an OTLP/JSON ExportTraceServiceRequest with synthetic content: the fake model answers every call with 42
// input, 17 output and 8 cache-read tokens.
const fixtureDir = "go/integration/semconv/testdata/dialects/"

const (
	callTokensIn  = 42
	callTokensOut = 17
)

// fixtureCase is what a user must see through the API after the fixture is ingested.
type fixtureCase struct {
	name string
	file string
	// llm is the number of model calls; every call has callTokensIn and callTokensOut tokens and the model "fake-model".
	llm int
	// cache is the cache-read tokens of each model call; nil when the case does not fix it.
	cache *int
	// turns is the number of turns of the trace (0: the case does not fix it).
	turns int
	// turnSpans are the span ids of the turns, when the case fixes which spans are the turns.
	turnSpans []string
	agent     string
	// conversation and user are the values the fixture sends; noConversation says it sends none.
	conversation   string
	noConversation bool
	user           string
	// noUser says the fixture sends no end user: no span has an end_user_ref.
	noUser bool
	// backend is the agent runtime the spans carry.
	backend string
	// tool is the tool call; callID, status, turnAdapter and toolAdapter are set when the case fixes them.
	tool, callID, toolStatus string
	turnAdapter, toolAdapter string
	// items are the ids of the retrieved items, in order.
	items []string
	// text is true when the turn text must be stored and not empty, and emptyText when it must be empty.
	text, emptyText bool
	// question and answer are the exact plain texts the turn must show (AC-1): the last user message of the fixture and
	// the final answer the fake model gave. system is the system prompt text that the question must not contain.
	question, answer, system string
	// questionFrom and answerFrom say that the turn shows the value of a stored attribute as it is (R3, R4): the
	// expected text is read from the fixture, trimmed, and a JSON-quoted string loses its quotes.
	questionFrom, answerFrom attrRef
	// toolResult is the result the tool of the fixture returned: the question must not hold it (AC-2).
	toolResult string
	// turnQA fixes the question and answer per turn, by the span id of the turn root, where the trace has several turns.
	turnQA map[string][2]string
	// toolInputPlain is true when the tool input of the turn must be the plain arguments, with no "tool: " prefix (AC-3).
	toolInputPlain bool
	// contentKeys are the content attributes of the fixture that the ledger must not keep.
	contentKeys []string
	// agentTurns is the number of agent turns of the trace: 0 where the turn is a fallback one (no span is an agent
	// invocation), the turn count where the spans are.
	agentTurns int
	// structureOnly skips the turn checks: the case fixes only the model calls and the tool call.
	structureOnly bool
}

// fixtureCases are F1-F15 of the compatibility spec, in order.
func fixtureCases() []fixtureCase {
	const question, answer = "What is the capital of France?", "The capital of France is Paris."
	genaiContent := []string{"gen_ai.input.messages", "gen_ai.output.messages"}
	toolContent := []string{"gen_ai.tool.call.arguments", "gen_ai.tool.call.result"}
	// The attributes of the span events where Strands puts the messages and the tool result.
	spanEventContent := []string{"content", "tool.result", "message"}
	return []fixtureCase{
		{
			name: "F1 OTel GenAI chat spans with content on the span", file: "otel-genai__openai-v2-2.4b0__chat-tool-experimental-span",
			llm: 2, turns: 1, text: true, contentKeys: genaiContent,

			question: question, toolResult: "Paris", answer: answer,
		},
		{
			name: "F2 OTel GenAI chat spans with content in logs: the text is empty", file: "otel-genai__openai-v2-2.4b0__chat-tool-experimental-event",
			llm: 2, turns: 1, emptyText: true,
		},
		{
			name: "F3 OpenInference LangChain agent with a retriever tool", file: "openinference__langchain-0.1.94__agent-retriever-tool",
			llm: 2, cache: new(8), turns: 1, tool: "search_docs", toolAdapter: "openinference", backend: "langchain", text: true,
			items:       []string{"3eacaa4e-6773-4711-b28b-fdd5970befa3", "05512aee-e5da-427c-ab6e-a4ba38d5405b"},
			contentKeys: []string{"input.value", "output.value", "llm.input_messages.0.message.content"},

			// Decision 1 (it replaces R3 for this case): the root stores JSON objects, so it yields to the documented
			// messages of the model calls, and the LangChain dump of its output is not shown.
			question: question, toolResult: "Paris", answer: answer,
		},
		{
			name: "F4 OpenLLMetry chat with a tool: the workflow is no agent turn", file: "openllmetry__traceloop-sdk-0.64.2__chat-tool",
			llm: 2, cache: new(8), turns: 1, tool: "get_capital", text: true,
			contentKeys: append([]string{"traceloop.entity.input", "traceloop.entity.output"}, genaiContent...),

			// Decision 1: the root input {"args": [], "kwargs": {}} is a JSON object, so it yields to the documented
			// messages of the model calls. R3: the root output null still shows as stored.
			question: question, toolResult: "Paris",
			answerFrom: attrRef{"23782aef91511dfe", "traceloop.entity.output"},
		},
		{
			name: "F5 Vercel AI SDK 6 experimental telemetry", file: "vercel-ai-sdk__ai-6.0.352__generate-text-tool-experimental-telemetry",
			llm: 2, turns: 1, conversation: "session-1", user: "user-1", tool: "get_capital", callID: "call_fake_1", toolAdapter: "vercel-ai",
			text: true, contentKeys: []string{"ai.prompt.messages", "ai.response.text", "ai.toolCall.args", "ai.toolCall.result"},

			question: question, toolResult: "Paris", answer: answer,
		},
		{
			name: "F6 Vercel AI SDK 7 legacy integration", file: "vercel-ai-sdk__ai-7.1.18__generate-text-tool-legacy-integration",
			// The fixture sends ai.settings.context.sessionId/userId only: no key of the compat table, so no conversation and no end user.
			llm: 2, turns: 1, noConversation: true, noUser: true, tool: "get_capital", callID: "call_fake_1", toolAdapter: "vercel-ai",
			text: true, contentKeys: []string{"ai.prompt.messages", "ai.response.text", "ai.toolCall.args", "ai.toolCall.result"},

			question: question, toolResult: "Paris", answer: answer,
		},
		{
			name: "F7 Vercel AI SDK 7 modern: no conversation", file: "vercel-ai-sdk__ai-7.1.18__generate-text-tool-modern",
			llm: 2, turns: 1, agentTurns: 1, turnSpans: []string{"4dbd92641ec08417"}, agent: "qa-fn", noConversation: true, tool: "get_capital", callID: "call_fake_1", toolAdapter: "otel-genai",
			contentKeys: append(slices.Clone(genaiContent), toolContent...),

			question: question, toolResult: "Paris", answer: answer,
		},
		{
			name: "F8 pydantic-ai agent with a tool", file: "pydantic-ai__pydantic-ai-default__agent-tool",
			llm: 2, turns: 1, agentTurns: 1, turnSpans: []string{"a3a01c6cdf27e1fb"}, agent: "qa_agent", conversation: "01a2a2ca-3bcd-75e2-bf86-fb51717cc795", backend: "pydantic-ai",
			tool: "get_capital", callID: "call_fake_1", turnAdapter: "otel-genai", toolAdapter: "otel-genai",
			contentKeys: append([]string{"pydantic_ai.all_messages", "final_result"}, append(slices.Clone(genaiContent), toolContent...)...),

			question: question, toolResult: "Paris", answer: answer, system: "Be brief.",
		},
		{
			name: "F9 MLflow autolog with a tool", file: "mlflow__mlflow-3.19.0__autolog-openai-tool",
			llm: 2, turns: 1, agentTurns: 1, turnSpans: []string{"e4d03c866e236733"}, agent: "qa_agent", tool: "get_capital",
			turnAdapter: "mlflow", toolAdapter: "mlflow", text: true, contentKeys: []string{"mlflow.spanInputs", "mlflow.spanOutputs", "mlflow.chat.tools"},

			// R4: the root stores {} as input, which is stored text: it shows as stored, with no fallback. The output
			// is a JSON-quoted answer.
			toolResult:   "Paris",
			questionFrom: attrRef{"e4d03c866e236733", "mlflow.spanInputs"}, answer: answer,
		},
		{
			name: "F10 Google ADK agent with a tool", file: "google-adk__google-adk-2.17.1__agent-tool",
			llm: 2, turns: 1, agentTurns: 1, turnSpans: []string{"68b6bc3725918061"}, agent: "qa_agent", conversation: "session-1", backend: "google-adk",
			tool: "get_capital", callID: "call_fake_1", turnAdapter: "otel-genai", toolAdapter: "otel-genai",
		},
		{
			name: "F11 Strands agent with a tool, content in span events", file: "strands__strands-agents-1.70.0__agent-tool-default",
			// The turn cache read (16) is checked per model call in the DB (8 each): no API read shows it.
			llm: 2, cache: new(8), turns: 1, agentTurns: 1, turnSpans: []string{"dd8d6c5f8fecb6a1"}, agent: "qa_agent", noConversation: true,
			tool: "get_capital", callID: "call_fake_1", toolStatus: "ok", turnAdapter: "otel-genai", toolAdapter: "otel-genai", text: true,
			contentKeys: spanEventContent,

			question: question, toolResult: "Paris", answer: answer, system: "Answer briefly.", toolInputPlain: true,
		},
		{
			name: "F12 Strands agent with the latest GenAI conventions", file: "strands__strands-agents-1.70.0__agent-tool-genai-latest",
			llm: 2, cache: new(8), turns: 1, agentTurns: 1, turnSpans: []string{"e9e0ed50f9f2603c"}, agent: "qa_agent", noConversation: true,
			tool: "get_capital", callID: "call_fake_1", toolStatus: "ok", turnAdapter: "otel-genai", toolAdapter: "otel-genai", text: true,
			contentKeys: append([]string{"gen_ai.system_instructions"}, toolContent...),

			question: question, toolResult: "Paris", answer: answer, system: "Answer briefly.", toolInputPlain: true,
		},
		{
			name: "F13 AgentCore shape: Strands with the AgentCore resource and a session id", file: "agentcore-shape__strands-agents-1.70.0__agent-tool-baggage",
			llm: 2, cache: new(8), turns: 1, agentTurns: 1, turnSpans: []string{"f1f555dc845d47cc"}, agent: "qa_agent", conversation: "sess-synthetic-1", backend: "agentcore",
			tool: "get_capital", callID: "call_fake_1", toolStatus: "ok", turnAdapter: "otel-genai", toolAdapter: "otel-genai", text: true,
			contentKeys: spanEventContent,

			question: question, toolResult: "Paris", answer: answer, system: "Answer briefly.", toolInputPlain: true,
		},
		{
			name: "F14 Semantic Kernel function call: structure only", file: "semantic-kernel__semantic-kernel-1.48.0__function-call",
			llm: 2, tool: "geo-get_capital", callID: "call_fake_1", structureOnly: true, contentKeys: toolContent,
		},
	}
}

// fxSpan is the part of an exported span that the test reads.
type fxSpan struct {
	SpanID string `json:"spanId"`
}

// fxScope, fxResource and fxExport keep every field of the fixture that the test does not read, so that a request that
// carries only some of its spans is still the library's own output.
type fxScope struct {
	Scope json.RawMessage   `json:"scope,omitempty"`
	Spans []json.RawMessage `json:"spans"`
}

type fxResource struct {
	Resource   json.RawMessage `json:"resource,omitempty"`
	ScopeSpans []fxScope       `json:"scopeSpans"`
}

type fxExport struct {
	ResourceSpans []fxResource `json:"resourceSpans"`
}

// spanIDOf is the span id of an exported span.
func spanIDOf(t *testing.T, raw json.RawMessage) string {
	t.Helper()
	var s fxSpan
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatalf("decode span: %v", err)
	}
	return s.SpanID
}

// spanCount is the number of spans of an export.
func (e fxExport) spanCount() int {
	n := 0
	for _, r := range e.ResourceSpans {
		for _, sc := range r.ScopeSpans {
			n += len(sc.Spans)
		}
	}
	return n
}

// only keeps the spans for which keep is true, with the resource and scope entries that still hold a span.
func (e fxExport) only(t *testing.T, keep func(id string) bool) fxExport {
	t.Helper()
	var out fxExport
	for _, r := range e.ResourceSpans {
		kept := fxResource{Resource: r.Resource}
		for _, sc := range r.ScopeSpans {
			scope := fxScope{Scope: sc.Scope}
			for _, sp := range sc.Spans {
				if keep(spanIDOf(t, sp)) {
					scope.Spans = append(scope.Spans, sp)
				}
			}
			if len(scope.Spans) > 0 {
				kept.ScopeSpans = append(kept.ScopeSpans, scope)
			}
		}
		if len(kept.ScopeSpans) > 0 {
			out.ResourceSpans = append(out.ResourceSpans, kept)
		}
	}
	return out
}

// fxTurn is a turn as the turn detail shows it (AnalyticsTurnDetailBody): the fields these cases read.
type fxTurn struct {
	Ref             string
	TokensIn        *int
	TokensOut       *int
	ConversationKey *string
	PrincipalRef    *string
	Agent           *struct{ Name *string }
	ToolCalls       []harness.ToolCall
}

// fxValue and fxText are the prompt and the answer of GET .../turns/{ref}/text.
type fxValue struct {
	State string
	Text  *string
}

type fxText struct {
	Prompt, Answer fxValue
	ToolCalls      []struct {
		ToolCallID string `json:"toolCallId"`
		Input      fxValue
		Output     fxValue
	}
}

// fxConversation is a conversation of the list (AnalyticsConversationSummaryBody).
type fxConversation struct {
	Key          string
	PrincipalRef *string
	TurnCount    int
}

// fxRun is a fixture that was ingested into a tenant of its own.
type fxRun struct {
	tenant  harness.Tenant
	cookie  string
	raw     []byte
	export  fxExport
	traceID string
}

func (r fxRun) cred() harness.Credential { return harness.Credential{Cookie: r.cookie} }

// loadFixture reads the fixture of the case and seeds a tenant for it; nothing is sent yet.
func loadFixture(t *testing.T, c fixtureCase) fxRun {
	t.Helper()
	raw := harness.ReadRepoFile(t, fixtureDir+c.file+".otlp.json")
	run := fxRun{raw: raw}
	if err := json.Unmarshal(raw, &run.export); err != nil {
		t.Fatalf("decode fixture %s: %v", c.file, err)
	}
	run.tenant, run.cookie = harness.SeedOwnedTenant(t, "dialect-fixture")
	return run
}

// send posts an export to /v1/traces and checks the answer: 200 with no partial success.
func (f *dialectSuite) send(t *testing.T, run *fxRun, body fxExport) {
	t.Helper()
	harness.AssertPartialSuccess(t, harness.PostTraces(t, f.s, run.tenant.Secret, body), harness.WireJSON)
	run.traceID = harness.One[string](t, `select distinct trace_id from span where environment_id = $1`, run.tenant.EnvironmentID)
}

// turns reads the turns of the ingested trace, as the API shows them.
func (f *dialectSuite) turns(t *testing.T, run fxRun) []fxTurn {
	t.Helper()
	return harness.TraceTurns[fxTurn](t, f.s, run.cred(), run.tenant, run.traceID)
}

func (f *dialectSuite) fixtureCases(t *testing.T) {
	for _, c := range fixtureCases() {
		t.Run(c.name, func(t *testing.T) { f.conforms(t, c) })
	}
}

// conforms ingests the fixture of the case and checks what the spec fixes for it.
func (f *dialectSuite) conforms(t *testing.T, c fixtureCase) {
	run := loadFixture(t, c)
	f.send(t, &run, run.export)
	f.assertConformance(t, c, run)
}

// assertConformance checks the ledger, the span columns and the reads of an ingested fixture.
func (f *dialectSuite) assertConformance(t *testing.T, c fixtureCase, run fxRun) {
	t.Helper()
	assertLedger(t, c, run)
	assertModelCalls(t, c, run)
	assertToolRow(t, c, run)
	assertColumns(t, c, run)
	assertAgentTurnSpans(t, c, run)
	if c.structureOnly {
		return
	}
	turns := f.turns(t, run)
	f.assertTurns(t, c, run, turns)
	f.assertConversations(t, c, run, len(turns))
	f.assertText(t, c, run, turns)
}

var keyPattern = regexp.MustCompile(`"key":"([^"]+)"`)

// contentValues are the synthetic prompt and answer that the fixtures carry: a content value of the ledger would show them.
var contentValues = []string{"capital of France", "Paris"}

// assertLedger checks that every span is in the ledger and that none of the content of the fixture is (G1).
func assertLedger(t *testing.T, c fixtureCase, run fxRun) {
	t.Helper()
	for _, key := range c.contentKeys {
		if !bytes.Contains(run.raw, []byte(`"`+key+`"`)) {
			t.Fatalf("the fixture has no content key %s: the case would prove nothing", key)
		}
	}
	events := harness.Rows[string](t, `select payload::text from evidence_event where environment_id = $1 and kind = 'span'`, run.tenant.EnvironmentID)
	harness.Equal(t, "span rows of the ledger", len(events), run.export.spanCount())
	harness.Equal(t, "span rows of the projection", harness.One[int](t, `select count(*)::int from span where environment_id = $1`, run.tenant.EnvironmentID), run.export.spanCount())
	var keys []string
	for _, payload := range events {
		for _, m := range keyPattern.FindAllStringSubmatch(payload, -1) {
			keys = append(keys, m[1])
		}
		for _, value := range contentValues {
			if bytes.Contains(run.raw, []byte(value)) && strings.Contains(payload, value) {
				t.Errorf("the ledger keeps the content %q: %s", value, payload)
			}
		}
	}
	for _, key := range c.contentKeys {
		if slices.Contains(keys, key) {
			t.Errorf("the ledger keeps the content key %s", key)
		}
	}
}

// modelCall is an LLM span of the projection.
type modelCall struct {
	SpanID    string  `db:"span_id"`
	Model     *string `db:"llm_model"`
	In        *int    `db:"tokens_in"`
	Out       *int    `db:"tokens_out"`
	CacheRead *int    `db:"cache_read"`
}

// assertModelCalls checks the model calls: their number, model and tokens, and that the totals count each call once (G2).
func assertModelCalls(t *testing.T, c fixtureCase, run fxRun) {
	t.Helper()
	calls := harness.Rows[modelCall](t, `select span_id, llm_model, llm_tokens_in::int as tokens_in, llm_tokens_out::int as tokens_out,
		llm_tokens_cache_read::int as cache_read from span where environment_id = $1 and llm_operation is not null order by started_at, span_id`,
		run.tenant.EnvironmentID)
	want := make([]modelCall, c.llm)
	for i, got := range calls {
		if i >= c.llm {
			break
		}
		want[i] = modelCall{SpanID: got.SpanID, Model: new("fake-model"), In: new(callTokensIn), Out: new(callTokensOut), CacheRead: got.CacheRead}
		if c.cache != nil {
			want[i].CacheRead = c.cache
		}
	}
	harness.Equal(t, "model calls", calls, want)
}

// toolRow is the projection of a tool span.
type toolRow struct {
	Name    string  `db:"tool_name"`
	CallID  *string `db:"tool_call_id"`
	Status  *string `db:"tool_status"`
	Adapter *string `db:"tool_adapter"`
}

// assertToolRow checks the one span of the tool call: its name, call id, status and the adapter that read it (G3).
func assertToolRow(t *testing.T, c fixtureCase, run fxRun) {
	t.Helper()
	rows := harness.Rows[toolRow](t, `select tool_name, tool_call_id, tool_status, tool_adapter from span
		where environment_id = $1 and tool_name = $2`, run.tenant.EnvironmentID, c.tool)
	if c.tool == "" {
		return
	}
	row := harness.Only(t, rows, "span of the tool "+c.tool)
	if c.callID != "" {
		harness.Equal(t, "tool call id", harness.Deref(t, row.CallID, "tool_call_id"), c.callID)
	}
	if c.toolStatus != "" {
		harness.Equal(t, "tool status", harness.Deref(t, row.Status, "tool_status"), c.toolStatus)
	}
	if c.toolAdapter != "" {
		harness.Equal(t, "tool adapter", harness.Deref(t, row.Adapter, "tool_adapter"), c.toolAdapter)
	}
}

// assertColumns checks the conversation, end user and backend columns of the spans of the trace.
func assertColumns(t *testing.T, c fixtureCase, run fxRun) {
	t.Helper()
	distinct := func(column string) []string {
		return harness.Rows[string](t, `select distinct `+column+` from span where environment_id = $1 and `+column+` is not null order by 1`, run.tenant.EnvironmentID)
	}
	if c.conversation != "" {
		harness.Equal(t, "conversation of the spans", distinct("conversation_key"), []string{c.conversation})
	}
	if c.noConversation {
		harness.Equal(t, "conversation of the spans", distinct("conversation_key"), []string{})
	}
	if c.noUser {
		harness.Equal(t, "end user of the spans", distinct("end_user_ref"), []string{})
	}
	if c.user != "" {
		harness.Equal(t, "end user of the spans", distinct("end_user_ref"), []string{c.user})
	}
	if c.backend != "" {
		harness.Equal(t, "backend of the spans", distinct("runtime"), []string{c.backend})
	}
}

// assertAgentTurnSpans checks which spans are agent turns: none for a fallback turn, and the turn roots when the spans are.
func assertAgentTurnSpans(t *testing.T, c fixtureCase, run fxRun) {
	t.Helper()
	agentSpans := harness.Rows[string](t, `select span_id from span where environment_id = $1 and turn_kind = 'agent' order by span_id`, run.tenant.EnvironmentID)
	if c.agentTurns == 0 {
		harness.Equal(t, "agent turn spans", agentSpans, []string{})
		return
	}
	for _, id := range c.turnSpans {
		if !slices.Contains(agentSpans, id) {
			t.Errorf("the turn root %s is not an agent turn span (agent turn spans: %v)", id, agentSpans)
		}
	}
}

// turnRoots are the span ids of the turns, from their refs ("<trace id>-<span id>").
func turnRoots(turns []fxTurn) []string {
	ids := harness.Pluck(turns, func(u fxTurn) string { return u.Ref[strings.LastIndex(u.Ref, "-")+1:] })
	slices.Sort(ids)
	return ids
}

// assertTurns checks the turns the API shows: their number and root spans, agent, token totals, tool call and items.
func (f *dialectSuite) assertTurns(t *testing.T, c fixtureCase, run fxRun, turns []fxTurn) {
	t.Helper()
	harness.Equal(t, "turn count", len(turns), c.turns)
	if c.turnSpans != nil {
		harness.Equal(t, "turn root spans", turnRoots(turns), c.turnSpans)
	}
	if c.agent != "" {
		for _, u := range turns {
			agent := harness.Deref(t, u.Agent, "agent of turn "+u.Ref)
			harness.Equal(t, "agent of turn "+u.Ref, harness.Deref(t, agent.Name, "agent name"), c.agent)
		}
	}
	agents := len(harness.Select(turns, func(u fxTurn) bool { return u.Agent != nil }))
	harness.Equal(t, "turns with an agent", agents, c.agentTurns)
	assertTurnTokens(t, c, turns)
	assertTurnTools(t, c, turns)
	assertItems(t, c, turns)
	if c.user != "" {
		for _, u := range turns {
			harness.Equal(t, "end user of turn "+u.Ref, harness.Deref(t, u.PrincipalRef, "principalRef"), c.user)
		}
	}
	if c.conversation != "" {
		for _, u := range turns {
			harness.Equal(t, "conversation of turn "+u.Ref, harness.Deref(t, u.ConversationKey, "conversationKey"), c.conversation)
		}
	}
	assertTurnAdapter(t, c, run)
}

// assertTurnTokens checks that the turns together count each model call once (G2).
func assertTurnTokens(t *testing.T, c fixtureCase, turns []fxTurn) {
	t.Helper()
	var in, out int
	for _, u := range turns {
		in += harness.Deref(t, u.TokensIn, "tokensIn of turn "+u.Ref)
		out += harness.Deref(t, u.TokensOut, "tokensOut of turn "+u.Ref)
	}
	harness.Equal(t, "tokens of the turns", [2]int{in, out}, [2]int{c.llm * callTokensIn, c.llm * callTokensOut})
}

// assertTurnTools checks the tool call of the turns, with its call id and status.
func assertTurnTools(t *testing.T, c fixtureCase, turns []fxTurn) {
	t.Helper()
	if c.tool == "" {
		return
	}
	var calls []harness.ToolCall
	for _, u := range turns {
		calls = append(calls, harness.Select(u.ToolCalls, func(tc harness.ToolCall) bool { return tc.ToolName == c.tool })...)
	}
	call := harness.Only(t, calls, "tool call "+c.tool)
	if c.callID != "" {
		harness.Equal(t, "call id", call.PairID, c.callID)
	}
	if c.toolStatus != "" {
		harness.Equal(t, "call status", call.Status, c.toolStatus)
	}
}

// assertItems checks that the retrieved items of the turn are the ids of the fixture, in order.
func assertItems(t *testing.T, c fixtureCase, turns []fxTurn) {
	t.Helper()
	if c.items == nil {
		return
	}
	var items []harness.ContextItem
	for _, u := range turns {
		for _, call := range u.ToolCalls {
			items = append(items, call.ContextItems...)
		}
	}
	slices.SortStableFunc(items, func(a, b harness.ContextItem) int { return a.Rank - b.Rank })
	harness.Equal(t, "retrieved items", harness.Pluck(items, func(i harness.ContextItem) string { return i.Ref }), c.items)
}

// assertTurnAdapter checks the adapter that read the agent turn spans of the trace (G3).
func assertTurnAdapter(t *testing.T, c fixtureCase, run fxRun) {
	t.Helper()
	if c.turnAdapter == "" {
		return
	}
	adapters := harness.Rows[string](t, `select distinct turn_adapter from span where environment_id = $1 and turn_kind = 'agent' order by 1`, run.tenant.EnvironmentID)
	harness.Equal(t, "adapter of the turn spans", adapters, []string{c.turnAdapter})
}

// assertConversations checks the conversation list: the conversation of the fixture holds the turns of the trace.
func (f *dialectSuite) assertConversations(t *testing.T, c fixtureCase, run fxRun, turns int) {
	t.Helper()
	if c.conversation == "" {
		return
	}
	list := harness.Paged[fxConversation](t, f.s, run.cred(), run.tenant.API()+"/conversations?"+harness.Window)
	got := harness.Find(t, list, "conversation "+c.conversation, func(v fxConversation) bool { return v.Key == c.conversation })
	harness.Equal(t, "turns of the conversation", got.TurnCount, turns)
	if c.user != "" {
		f.assertEndUserFound(t, c, run)
		harness.Equal(t, "end user of the conversation", harness.Deref(t, got.PrincipalRef, "principalRef"), c.user)
	}
}

// assertText checks the turn text: stored and not empty where the spec says so, empty where the content is out of scope.
func (f *dialectSuite) assertText(t *testing.T, c fixtureCase, run fxRun, turns []fxTurn) {
	t.Helper()
	if !c.text && !c.emptyText && c.question == "" && c.turnQA == nil {
		return
	}
	if c.questionFrom.key != "" {
		c.question = storedText(t, run, c.questionFrom)
	}
	if c.answerFrom.key != "" {
		c.answer = storedText(t, run, c.answerFrom)
	}
	for _, u := range turns {
		text := harness.OK[fxText](t, harness.Get(t, f.s, run.cred(), run.tenant.API()+"/turns/"+u.Ref+"/text"))
		checkText(t, c, u.Ref+" prompt", text.Prompt)
		checkText(t, c, u.Ref+" answer", text.Answer)
		assertPlainText(t, c, u, text)
	}
}

// attrRef names a string attribute of a span of the fixture.
type attrRef struct{ span, key string }

// storedText is what the turn text must show for a stored attribute that is not read as messages: the stored string,
// trimmed, and without the quotes when it is a JSON-quoted string. The value comes from the fixture, not from the reader.
func storedText(t *testing.T, run fxRun, ref attrRef) string {
	t.Helper()
	var attrs []struct {
		Key   string `json:"key"`
		Value struct {
			StringValue *string `json:"stringValue"`
		} `json:"value"`
	}
	if err := json.Unmarshal(spanAttributes(t, run, ref.span), &attrs); err != nil {
		t.Fatalf("decode the attributes of span %s: %v", ref.span, err)
	}
	for _, a := range attrs {
		if a.Key == ref.key && a.Value.StringValue != nil {
			return unquoteText(*a.Value.StringValue)
		}
	}
	t.Fatalf("the fixture has no %s on span %s", ref.key, ref.span)
	return ""
}

// spanAttributes is the raw attribute list of a span of the fixture.
func spanAttributes(t *testing.T, run fxRun, spanID string) json.RawMessage {
	t.Helper()
	for _, rs := range run.export.ResourceSpans {
		for _, ss := range rs.ScopeSpans {
			for _, raw := range ss.Spans {
				if spanIDOf(t, raw) != spanID {
					continue
				}
				var span struct{ Attributes json.RawMessage }
				if err := json.Unmarshal(raw, &span); err != nil {
					t.Fatalf("decode span %s: %v", spanID, err)
				}
				return span.Attributes
			}
		}
	}
	t.Fatalf("the fixture has no span %s", spanID)
	return nil
}

// unquoteText trims a stored value and removes the quotes of a JSON-quoted string.
func unquoteText(stored string) string {
	text := strings.TrimSpace(stored)
	var quoted string
	if strings.HasPrefix(text, `"`) && json.Unmarshal([]byte(text), &quoted) == nil {
		return strings.TrimSpace(quoted)
	}
	return text
}

// textOf is the text of a value, "" when it has none.
func textOf(v fxValue) string {
	if v.Text == nil {
		return ""
	}
	return *v.Text
}

// assertPlainText checks the Question, the Answer and the tool input of a turn as plain text (AC-1, AC-2, AC-3).
func assertPlainText(t *testing.T, c fixtureCase, u fxTurn, text fxText) {
	t.Helper()
	question, answer := c.question, c.answer
	if qa, ok := c.turnQA[turnRoots([]fxTurn{u})[0]]; ok {
		question, answer = qa[0], qa[1]
	}
	if question == "" {
		return
	}
	// AC-1: the question is exactly the last user message, the answer exactly the final answer.
	harness.Equal(t, "AC-1 question of turn "+u.Ref, textOf(text.Prompt), question)
	harness.Equal(t, "AC-1 answer of turn "+u.Ref, textOf(text.Answer), answer)
	if c.system != "" && strings.Contains(textOf(text.Prompt), c.system) {
		t.Errorf("AC-1 the question of turn %s has the system prompt %q: %q", u.Ref, c.system, textOf(text.Prompt))
	}
	// AC-2: the question holds neither the answer nor the tool result of the fixture.
	if strings.Contains(textOf(text.Prompt), answer) || (c.toolResult != "" && strings.Contains(textOf(text.Prompt), c.toolResult)) {
		t.Errorf("AC-2 the question of turn %s has the answer %q or the tool result %q: %q", u.Ref, answer, c.toolResult, textOf(text.Prompt))
	}
	if c.toolInputPlain {
		assertToolInputPlain(t, u, text)
	}
}

// assertToolInputPlain checks that the tool input of the turn is the plain arguments of the call (AC-3).
func assertToolInputPlain(t *testing.T, u fxTurn, text fxText) {
	t.Helper()
	call := harness.Only(t, text.ToolCalls, "tool call text of turn "+u.Ref)
	got := textOf(call.Input)
	if strings.HasPrefix(got, "tool:") {
		t.Errorf("AC-3 the tool input of turn %s has the prefix %q: %q", u.Ref, "tool: ", got)
	}
	var args map[string]string
	if err := json.Unmarshal([]byte(got), &args); err != nil {
		t.Errorf("AC-3 the tool input of turn %s is not the plain arguments: %q", u.Ref, got)
		return
	}
	harness.Equal(t, "AC-3 tool arguments of turn "+u.Ref, args, map[string]string{"country": "Paris"})
}

// checkText checks one text of a turn against what the case fixes.
func checkText(t *testing.T, c fixtureCase, what string, v fxValue) {
	t.Helper()
	got := ""
	if v.Text != nil {
		got = *v.Text
	}
	if c.text && got == "" {
		t.Errorf("turn %s is empty (state %s)", what, v.State)
	}
	if c.emptyText && got != "" {
		t.Errorf("turn %s is not empty, but the content is not in the spans", what)
	}
}

// liveKitTurns are the span ids of the two agent_turn spans of the LiveKit fixture; its root, agent_session, is no turn.
var liveKitTurns = []string{"9b10940c40ff9ac7", "be10ee2147278b6c"}

const liveKitRoot = "6f5058114b7bed73"

// liveKitCase is F15: two turns, one per agent_turn.
func liveKitCase() fixtureCase {
	return fixtureCase{
		name: "F15 LiveKit session with two turns", file: "livekit__livekit-agents-1.9.7__text-two-turns-tool",
		llm: 3, cache: new(8), turns: 2, agentTurns: 2, turnSpans: liveKitTurns, agent: "qa", noConversation: true,
		tool: "get_capital", callID: "call_fake_1", turnAdapter: "otel-genai", toolAdapter: "otel-genai",
		turnQA: map[string][2]string{
			"9b10940c40ff9ac7": {"What is the capital of France?", "The capital of France is Paris."},
			"be10ee2147278b6c": {"Thanks. And of Spain?", "The capital of France is Paris."},
		},
		system:      "Answer briefly.",
		contentKeys: []string{"lk.pii.user_input", "lk.pii.response.text", "lk.pii.chat_ctx", "lk.pii.function_tool.arguments", "lk.pii.function_tool.output"},
	}
}

// liveKitRootLast sends the trace in two requests, every span but the root and then the root, and reads the turns after each.
func (f *dialectSuite) liveKitRootLast(t *testing.T) {
	c := liveKitCase()
	run := loadFixture(t, c)
	isRoot := func(id string) bool { return id == liveKitRoot }
	f.send(t, &run, run.export.only(t, func(id string) bool { return !isRoot(id) }))
	before := f.turns(t, run)
	harness.Equal(t, "turn root spans before the root arrives", turnRoots(before), liveKitTurns)
	f.send(t, &run, run.export.only(t, isRoot))
	after := f.turns(t, run)
	harness.Equal(t, "turn root spans after the root arrives", turnRoots(after), liveKitTurns)
	f.assertConformance(t, c, run)
	// The root is no agent: the environment has one agent, qa.
	harness.Equal(t, "agents", f.agentIDs(t, run.cookie, run.tenant.EnvironmentID), []string{"qa"})
	harness.Equal(t, "spans named agent_session as agent", harness.One[int](t, `select count(*)::int from span
		where environment_id = $1 and agent_name = 'agent_session'`, run.tenant.EnvironmentID), 0)
}

// plainPrompt is a stored value with no message structure.
const plainPrompt = "Please summarise the quarterly report in one line."

// unstructuredPromptPattern matches the prompt attributes of the Vercel AI SDK 6 fixture: the span-level ai.prompt and the
// ai.prompt.messages of the model calls.
var unstructuredPromptPattern = regexp.MustCompile(`("key": "ai\.prompt(?:\.messages)?",\s*"value": \{\s*"stringValue": )"(?:[^"\\]|\\.)*"`)

// plainPromptStaysUnchanged is AC-4: the fixture of the Vercel AI SDK 6 with every prompt attribute replaced by a plain
// sentence shows that sentence as the question, unchanged.
func (f *dialectSuite) plainPromptStaysUnchanged(t *testing.T) {
	c := fixtureCase{name: "AC-4", file: "vercel-ai-sdk__ai-6.0.352__generate-text-tool-experimental-telemetry"}
	run := loadFixture(t, c)
	quoted, err := json.Marshal(plainPrompt)
	if err != nil {
		t.Fatalf("encode the prompt: %v", err)
	}
	run.raw = unstructuredPromptPattern.ReplaceAll(run.raw, append([]byte("${1}"), quoted...))
	if !bytes.Contains(run.raw, quoted) {
		t.Fatalf("the plain prompt is not in the fixture: the case would prove nothing")
	}
	if err := json.Unmarshal(run.raw, &run.export); err != nil {
		t.Fatalf("decode the changed fixture: %v", err)
	}
	f.send(t, &run, run.export)
	for _, u := range f.turns(t, run) {
		text := harness.OK[fxText](t, harness.Get(t, f.s, run.cred(), run.tenant.API()+"/turns/"+u.Ref+"/text"))
		harness.Equal(t, "AC-4 question of turn "+u.Ref, textOf(text.Prompt), plainPrompt)
		harness.Equal(t, "AC-4 answer of turn "+u.Ref, textOf(text.Answer), "The capital of France is Paris.")
	}
}

// attrEdit replaces the stored string value old of the attribute key by new, in every span that has that exact value.
type attrEdit struct{ key, old, new string }

// editedRun ingests a fixture whose stored values are replaced, and returns the run and its turns.
func (f *dialectSuite) editedRun(t *testing.T, file string, edits ...attrEdit) (fxRun, []fxTurn) {
	t.Helper()
	run := loadFixture(t, fixtureCase{file: file})
	for _, e := range edits {
		oldLit, err := json.Marshal(e.old)
		if err != nil {
			t.Fatalf("encode %q: %v", e.old, err)
		}
		newLit, err := json.Marshal(e.new)
		if err != nil {
			t.Fatalf("encode %q: %v", e.new, err)
		}
		re := regexp.MustCompile(`("key": ` + regexp.QuoteMeta(`"`+e.key+`"`) + `,\s*"value": \{\s*"stringValue": )` + regexp.QuoteMeta(string(oldLit)))
		if !re.Match(run.raw) {
			t.Fatalf("the fixture %s has no %s = %q: the case would prove nothing", file, e.key, e.old)
		}
		run.raw = re.ReplaceAll(run.raw, append([]byte("${1}"), bytes.ReplaceAll(newLit, []byte("$"), []byte("$$"))...))
	}
	if err := json.Unmarshal(run.raw, &run.export); err != nil {
		t.Fatalf("decode the changed fixture: %v", err)
	}
	f.send(t, &run, run.export)
	return run, f.turns(t, run)
}

// turnText reads GET .../turns/{ref}/text of a turn.
func (f *dialectSuite) turnText(t *testing.T, run fxRun, u fxTurn) fxText {
	t.Helper()
	return harness.OK[fxText](t, harness.Get(t, f.s, run.cred(), run.tenant.API()+"/turns/"+u.Ref+"/text"))
}

const (
	mlflowFixture = "mlflow__mlflow-3.19.0__autolog-openai-tool"
	strandsLatest = "strands__strands-agents-1.70.0__agent-tool-genai-latest"
	vercel6       = "vercel-ai-sdk__ai-6.0.352__generate-text-tool-experimental-telemetry"
	asked         = "What is the capital of France?"
	replied       = "The capital of France is Paris."
)

// unknownShapeQuestionStaysUnchanged is C7: a question object that is no known shape shows as it is stored.
func (f *dialectSuite) unknownShapeQuestionStaysUnchanged(t *testing.T) {
	for _, stored := range []string{`{"a":1,"b":[1,2]}`, `{"city":"Paris"}`} {
		t.Run(stored, func(t *testing.T) {
			run, turns := f.editedRun(t, vercel6,
				attrEdit{"ai.prompt", `{"prompt":"` + asked + `"}`, stored},
				attrEdit{"ai.prompt.messages", `[{"role":"user","content":[{"type":"text","text":"` + asked + `"}]}]`, stored})
			for _, u := range turns {
				text := f.turnText(t, run, u)
				harness.Equal(t, "C7 question of turn "+u.Ref, textOf(text.Prompt), stored)
				harness.Equal(t, "C7 answer of turn "+u.Ref, textOf(text.Answer), replied)
			}
		})
	}
}

// namedObjectsStayUnchanged is R3: a named-input object as the question and an output object that holds the input and the
// output show as stored; nothing is picked out of them.
func (f *dialectSuite) namedObjectsStayUnchanged(t *testing.T) {
	t.Run("question", func(t *testing.T) {
		const stored = `{"query":"x","top_k":5}`
		run, turns := f.editedRun(t, vercel6,
			attrEdit{"ai.prompt", `{"prompt":"` + asked + `"}`, stored},
			attrEdit{"ai.prompt.messages", `[{"role":"user","content":[{"type":"text","text":"` + asked + `"}]}]`, stored})
		for _, u := range turns {
			harness.Equal(t, "R3 question of turn "+u.Ref, textOf(f.turnText(t, run, u).Prompt), stored)
		}
	})
	t.Run("answer", func(t *testing.T) {
		stored := `{"input": "` + asked + `", "output": "` + replied + `"}`
		run, turns := f.editedRun(t, mlflowFixture, attrEdit{"mlflow.spanOutputs", `"` + replied + `"`, stored})
		for _, u := range turns {
			harness.Equal(t, "R3 answer of turn "+u.Ref, textOf(f.turnText(t, run, u).Answer), stored)
		}
	})
}

// notReadShapes are values that no documented format reads (R1 strictness, R2 roles, R3): each shows as stored.
var notReadShapes = []struct{ name, stored string }{
	{"R3 query and result object", `{"query":"q","result":"r"}`},
	{"R3 choices object", `{"choices":[{"message":{"role":"assistant","content":"r"}}]}`},
	{"R3 LangChain constructor form", `{"lc":1,"type":"constructor","id":["langchain","schema","messages","HumanMessage"],"kwargs":{"content":"hi"}}`},
	{"R1 list of bare strings", `["a","b"]`},
	{"R1 content as a single object", `[{"role":"user","content":{"text":"x"}},{"role":"assistant","content":{"text":"y"}}]`},
}

// nowReadShapes are the values of groups B and C that the one turn-text reader reads (AC-3): the question is the text of
// the last user message, the answer the text of the last assistant message. A question input ends with that user message:
// after a reply with no tool call the latest question would not be in the input. Decisions 2 and 11: under a generic key
// (the answer, mlflow.spanOutputs) the roles human, ai and model are no OpenAI or Anthropic list, and a request object in
// an output key is not read: those answers show as stored.
var nowReadShapes = []struct{ name, input, output, question, answer string }{
	{
		"group B LangChain human and ai roles",
		`[{"role":"human","content":"older"},{"role":"ai","content":"reply"},{"role":"human","content":"hi"}]`,
		`[{"role":"human","content":"hi"},{"role":"ai","content":"yo"}]`,
		"hi", `[{"role":"human","content":"hi"},{"role":"ai","content":"yo"}]`,
	},
	{
		"R-g human and model roles in one chat list",
		`[{"role":"human","content":"older"},{"role":"model","content":"reply"},{"role":"human","content":"hi"}]`,
		`[{"role":"human","content":"hi"},{"role":"model","content":"yo"}]`,
		"hi", `[{"role":"human","content":"hi"},{"role":"model","content":"yo"}]`,
	},
	{
		"group C request object with extra keys",
		`{"model":"m","messages":[{"role":"user","content":"older"},{"role":"assistant","content":"reply"},{"role":"user","content":"hi"}],"tools":[]}`,
		`{"model":"m","messages":[{"role":"user","content":"hi"},{"role":"assistant","content":"yo"}],"tools":[]}`,
		"hi", `{"model":"m","messages":[{"role":"user","content":"hi"},{"role":"assistant","content":"yo"}],"tools":[]}`,
	},
}

// nowReadShapesShowPlainText shows each value of nowReadShapes as the question and as the answer of a turn.
func (f *dialectSuite) nowReadShapesShowPlainText(t *testing.T) {
	for _, tc := range nowReadShapes {
		f.shapeAsQuestionAndAnswer(t, tc.name, tc.input, tc.output, tc.question, tc.answer)
	}
}

// shapeAsQuestionAndAnswer shows input as the question of a turn and output as the answer of a turn and checks the two texts.
func (f *dialectSuite) shapeAsQuestionAndAnswer(t *testing.T, name, input, output, wantQuestion, wantAnswer string) {
	t.Run(name+" as question", func(t *testing.T) {
		run, turns := f.editedRun(t, vercel6,
			attrEdit{"ai.prompt", `{"prompt":"` + asked + `"}`, input},
			attrEdit{"ai.prompt.messages", `[{"role":"user","content":[{"type":"text","text":"` + asked + `"}]}]`, input})
		for _, u := range turns {
			harness.Equal(t, "question of turn "+u.Ref, textOf(f.turnText(t, run, u).Prompt), wantQuestion)
		}
	})
	t.Run(name+" as answer", func(t *testing.T) {
		f.assertStoredAnswer(t, output, wantAnswer)
	})
}

// notReadShapesStayUnchanged shows each value of notReadShapes as the question and as the answer of a turn.
func (f *dialectSuite) notReadShapesStayUnchanged(t *testing.T) {
	for _, tc := range notReadShapes {
		f.shapeAsQuestionAndAnswer(t, tc.name, tc.stored, tc.stored, tc.stored, tc.stored)
	}
}

// noStoredTextFallsBackToModelCalls is R4: a turn span with no stored text at all shows the text of its model calls.
func (f *dialectSuite) noStoredTextFallsBackToModelCalls(t *testing.T) {
	run := loadFixture(t, fixtureCase{file: "openllmetry__traceloop-sdk-0.64.2__chat-tool"})
	var doc map[string]any
	if err := json.Unmarshal(run.raw, &doc); err != nil {
		t.Fatalf("decode the fixture: %v", err)
	}
	removed := 0
	eachSpan(doc, func(span map[string]any) {
		if span["spanId"] != "23782aef91511dfe" {
			return
		}
		kept := []any{}
		for _, a := range span["attributes"].([]any) {
			if k := a.(map[string]any)["key"]; k == "traceloop.entity.input" || k == "traceloop.entity.output" {
				removed++
				continue
			}
			kept = append(kept, a)
		}
		span["attributes"] = kept
	})
	if removed != 2 {
		t.Fatalf("removed %d stored texts of the root, want 2: the case would prove nothing", removed)
	}
	body, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("encode the changed fixture: %v", err)
	}
	run.raw = body
	if err := json.Unmarshal(body, &run.export); err != nil {
		t.Fatalf("decode the changed fixture: %v", err)
	}
	f.send(t, &run, run.export)
	for _, u := range f.turns(t, run) {
		text := f.turnText(t, run, u)
		harness.Equal(t, "R4 question of turn "+u.Ref, textOf(text.Prompt), asked)
		harness.Equal(t, "R4 answer of turn "+u.Ref, textOf(text.Answer), replied)
	}
}

// eachSpan calls fn with every span of a decoded OTLP export.
func eachSpan(doc map[string]any, fn func(span map[string]any)) {
	for _, rs := range doc["resourceSpans"].([]any) {
		for _, ss := range rs.(map[string]any)["scopeSpans"].([]any) {
			for _, sp := range ss.(map[string]any)["spans"].([]any) {
				fn(sp.(map[string]any))
			}
		}
	}
}

// toolResultShapes is C6: a tool result shows its text only for the parts shape; any other value shows as stored.
func (f *dialectSuite) toolResultShapes(t *testing.T) {
	rich := `[{"text":"chunk","source":"doc.pdf","score":0.9}]`
	for _, tc := range []struct{ name, stored, want string }{
		{"parts list", `[{"text": "Paris"}]`, "Paris"},
		{"text object", `{"type":"text","text":"Paris"}`, "Paris"},
		{"parts with other keys", rich, rich},
		{"toolResult wrapper with a strict parts list", `[{"toolResult":{"status":"success","content":[{"text":"Paris"}]}}]`, "Paris"},
		{
			"toolResult wrapper with a json part", `[{"toolResult":{"status":"success","content":[{"json":{"temp":21,"city":"Paris"}}]}}]`,
			`[{"toolResult":{"status":"success","content":[{"json":{"temp":21,"city":"Paris"}}]}}]`,
		},
		{
			"toolResult wrapper with a rich text part", `{"toolResult":{"content":[{"text":"chunk","source":"doc.pdf","score":0.9}]}}`,
			`{"toolResult":{"content":[{"text":"chunk","source":"doc.pdf","score":0.9}]}}`,
		},
		{"parts with an empty text", `[{"text":""}]`, `[{"text":""}]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			run, turns := f.editedRun(t, strandsLatest, attrEdit{"gen_ai.tool.call.result", `[{"text": "Paris"}]`, tc.stored})
			for _, u := range turns {
				call := harness.Only(t, f.turnText(t, run, u).ToolCalls, "tool call text of turn "+u.Ref)
				harness.Equal(t, "C6 tool result of turn "+u.Ref, textOf(call.Output), tc.want)
			}
		})
	}
}

// assertStoredAnswer stores the value as the answer of the mlflow fixture and checks that every turn shows want.
func (f *dialectSuite) assertStoredAnswer(t *testing.T, stored, want string) {
	t.Helper()
	run, turns := f.editedRun(t, mlflowFixture, attrEdit{"mlflow.spanOutputs", `"` + replied + `"`, stored})
	for _, u := range turns {
		harness.Equal(t, "answer of turn "+u.Ref, textOf(f.turnText(t, run, u).Answer), want)
	}
}

// toolCallOnlyAnswers is RR-01: an assistant message with no text and tool calls in a documented shape (OTel GenAI
// `tool_call` parts, OpenAI chat `tool_calls`) shows one line per call; any other value shows as stored.
func (f *dialectSuite) toolCallOnlyAnswers(t *testing.T) {
	const line = `Tool call requested: get_weather {"city":"Paris"}`
	const secondLine = `Tool call requested: get_time {"zone":"CET"}`
	for _, tc := range []struct{ name, stored, want string }{
		{
			"AC-1 OTel GenAI tool_call part",
			`[{"role":"assistant","parts":[{"type":"tool_call","name":"get_weather","id":"call_1","arguments":{"city":"Paris"}}],"finish_reason":"tool_calls"}]`,
			line,
		},
		{
			"AC-2 chat tool_calls with JSON-encoded arguments",
			`[{"role":"assistant","content":null,"tool_calls":[{"id":"call_1","type":"function","function":{"name":"get_weather","arguments":"{\"city\":\"Paris\"}"}}]}]`,
			line,
		},
		{
			"AC-3 two calls give two lines, in order",
			`[{"role":"assistant","content":null,"tool_calls":[{"id":"call_1","type":"function","function":{"name":"get_weather","arguments":"{\"city\":\"Paris\"}"}},{"id":"call_2","type":"function","function":{"name":"get_time","arguments":{"zone":"CET"}}}]}]`,
			line + "\n" + secondLine,
		},
		{
			"AC-3 an unknown part type stays not read",
			`[{"role":"assistant","parts":[{"type":"function_call_x","name":"get_weather","arguments":{"city":"Paris"}}]}]`,
			`[{"role":"assistant","parts":[{"type":"function_call_x","name":"get_weather","arguments":{"city":"Paris"}}]}]`,
		},
		{
			"AC-3d tool_calls null keeps the text answer",
			`[{"role":"assistant","content":"` + replied + `","tool_calls":null}]`,
			replied,
		},
		{
			"AC-3e an OTel tool_call part without arguments",
			`[{"role":"assistant","parts":[{"type":"tool_call","name":"get_time"}]}]`,
			`Tool call requested: get_time`,
		},
		{
			"AC-3 text wins over tool calls",
			`[{"role":"assistant","content":"` + replied + `","tool_calls":[{"id":"call_1","type":"function","function":{"name":"get_weather","arguments":"{}"}}]}]`,
			replied,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f.assertStoredAnswer(t, tc.stored, tc.want)
		})
	}
}

// invalidToolCallsAreLeftOut is E-8 (it replaces RR-01 "the whole value shown as stored"): the answer is what the reader shows
// when the invalid tool-call entries are left out, the text parts and the lines of the valid calls; nothing left gives an
// empty answer. The answer is always marked cleaned, and Show original gives the stored value.
func (f *dialectSuite) invalidToolCallsAreLeftOut(t *testing.T) {
	const validLine = `Tool call requested: get_weather {}`
	for _, tc := range []struct{ name, stored, want string }{
		{"AC-3c tool_calls key on an OTel parts message", `[{"role":"assistant","parts":[],"tool_calls":[{"id":"call_1","type":"function","function":{"name":"get_weather","arguments":"{}"}}]}]`, ""},
		{"chat entry without type function", `[{"role":"assistant","content":null,"tool_calls":[{"id":"call_1","function":{"name":"get_weather","arguments":"{}"}}]}]`, ""},
		{"chat entry with an empty function name", `[{"role":"assistant","content":null,"tool_calls":[{"id":"call_1","type":"function","function":{"name":"","arguments":"{}"}}]}]`, ""},
		{"chat entry without arguments", `[{"role":"assistant","content":null,"tool_calls":[{"id":"call_1","type":"function","function":{"name":"get_weather"}}]}]`, ""},
		{"OTel tool_call part with an empty name", `[{"role":"assistant","parts":[{"type":"tool_call","name":"","arguments":{"city":"Paris"}}]}]`, ""},
		{
			"one valid and one invalid chat call",
			`[{"role":"assistant","content":null,"tool_calls":[{"id":"call_1","type":"function","function":{"name":"get_weather","arguments":"{}"}},{"id":"call_2","type":"function","function":{"name":"","arguments":"{}"}}]}]`,
			validLine,
		},
		{
			"one valid and one invalid OTel call",
			`[{"role":"assistant","parts":[{"type":"tool_call","name":"get_weather","arguments":{"city":"Paris"}},{"type":"tool_call","name":"","arguments":{}}]}]`,
			`Tool call requested: get_weather {"city":"Paris"}`,
		},
		{
			"E-8 mixed forms: OTel parts and a tool_calls key",
			`[{"role":"assistant","parts":[{"type":"tool_call","name":"get_weather","arguments":{"city":"Paris"}}],"tool_calls":[{"id":"call_1","type":"function","function":{"name":"get_time","arguments":"{}"}}]}]`,
			`Tool call requested: get_weather {"city":"Paris"}`,
		},
		{
			"E-8 mixed forms: chat content with a tool_call part and tool_calls",
			`[{"role":"assistant","content":[{"type":"tool_call","name":"get_time","arguments":{}}],"tool_calls":[{"id":"call_1","type":"function","function":{"name":"get_weather","arguments":"{\"city\":\"Paris\"}"}}]}]`,
			`Tool call requested: get_weather {"city":"Paris"}`,
		},
		{
			"AC-3b a tool_call part inside a chat content list",
			`[{"role":"assistant","content":[{"type":"tool_call","name":"get_weather","arguments":{"city":"Paris"}}]}]`, "",
		},
	} {
		t.Run(tc.name, func(t *testing.T) { f.assertCleanedAnswer(t, tc.stored, tc.want) })
	}
}

func TestDialectFixtures(t *testing.T) {
	f := &dialectSuite{s: harness.StartServer(t)}
	f.fixtureCases(t)
	t.Run("C7 a question object that is no known shape: shown unchanged", f.unknownShapeQuestionStaysUnchanged)
	t.Run("R3 named-input and input-output objects: shown as stored", f.namedObjectsStayUnchanged)
	t.Run("R1-R3 values that no documented format reads: shown as stored", f.notReadShapesStayUnchanged)
	t.Run("AC-3 groups B and C: questions in plain text, answers under a generic key as stored (decisions 2, 11)", f.nowReadShapesShowPlainText)
	t.Run("R-a a LangChain dump with typed tool_calls: shown as stored (decision 2)", f.langChainToolCallsRead)
	t.Run("R-b Detail, the chat and the questions list show the same question: indexed messages and event text", f.sameQuestionInDetailChatAndQuestionsList)
	t.Run("R-d a Vercel prompt object under a generic key: shown as stored", f.vercelObjectUnderGenericKeyStaysUnchanged)
	t.Run("AC-2 a long question: the same text in Detail, the chat and the questions list", f.longQuestionsShowTheSameText)
	t.Run("R-c a bare text block list in a generic attribute: shown as stored", f.bareTextBlocksStayUnchanged)
	t.Run("R4 a turn span with no stored text: the text of its model calls", f.noStoredTextFallsBackToModelCalls)
	t.Run("C6 a tool result: text only for the parts shape, any other value unchanged", f.toolResultShapes)
	t.Run("RR-01 an Answer that holds only tool calls: one line per call", f.toolCallOnlyAnswers)
	t.Run("E-8 an invalid tool-call entry: left out of the answer, cleaned, original gives the stored value", f.invalidToolCallsAreLeftOut)
	t.Run("AC-4 Vercel AI SDK 6 with a prompt that has no message structure: shown unchanged", f.plainPromptStaysUnchanged)
	t.Run("F15 LiveKit session with two turns: the same two turns whether the root span arrives last or not", f.liveKitRootLast)
}

// endUserRow is the part of an end-user search row that the cases read.
type endUserRow struct {
	Environment                         string
	Traces, Spans, Conversations, Turns int
}

// assertEndUserFound checks that the end user of the fixture is found by the end-user search of the project, with the
// trace, the conversation and the turn.
func (f *dialectSuite) assertEndUserFound(t *testing.T, c fixtureCase, run fxRun) {
	t.Helper()
	r := harness.API(t, f.s, run.cred(), http.MethodPost, "/api/v1/projects/"+run.tenant.ProjectID+"/end-users/search", map[string]any{"userId": c.user})
	found := harness.OK[struct{ Rows []endUserRow }](t, r)
	row := harness.Only(t, found.Rows, "search row of the environment")
	harness.Equal(t, "end user rows", [3]int{row.Traces, row.Conversations, row.Turns}, [3]int{1, 1, 1})
	if row.Spans == 0 {
		t.Errorf("the search finds no span of %s", c.user)
	}
}
