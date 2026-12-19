//go:build integration

package projection

import (
	"slices"
	"strings"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// plain is a tenant, its session, and the server: the setup of a test of the turns of traces that have no step.
type plain struct {
	s      *harness.Server
	tenant harness.Tenant
	cred   harness.Credential
}

func newPlain(t *testing.T, s *harness.Server, label string) plain {
	t.Helper()
	tenant := harness.SeedTenant(t, label)
	return plain{s, tenant, harness.OwnerCredential(t, tenant)}
}

// send posts the spans of one trace as a request.
func (p plain) send(t *testing.T, spans ...harness.OTLPSpan) {
	t.Helper()
	harness.IngestOK(t, p.s, p.tenant.Secret, harness.RequestBody("svc", spans...))
}

// turns are the turn details of the trace labelled n, as the API reads them.
func (p plain) turns(t *testing.T, n int) []harness.TurnDetail {
	t.Helper()
	return harness.TraceTurns[harness.TurnDetail](t, p.s, p.cred, p.tenant, harness.TraceOf(n))
}

// ref is the span ref of the span labelled span of the trace labelled trace.
func (p plain) ref(trace, span int) string {
	return harness.StableRef(p.tenant.EnvironmentID, harness.TraceOf(trace), harness.SpanOf(span))
}

func TestTurnsWithoutStep(t *testing.T) {
	s := harness.StartServer(t)
	t.Run("traces without a step keep the turns of today", func(t *testing.T) {
		for _, c := range []struct {
			label, name string
			run         func(*testing.T, plain)
		}{
			{"uc14-agents", "the spans of two agents in two steps, with no step or pipeline key, give one turn of the trace that owns every tool call, item and operation", agentsWithoutKeys},
			{"uc14-plain", "a trace with only an LLM call gets its trace-root turn; a trace with only an HTTP call gives an App call with no turn", rootTurns},
			{"uc14-chain-step", "a chat CHAIN with a step that has an LLM call keeps its turn, conversation and tokens", chainWithStep},
			{"uc14-tool-step", "an HTTP call in an agentless step under the tool of a chat agent is of that tool and turn, and names the step", httpInStep},
			{"uc14-data-write", "an HTTP call under data.write keeps the turn of the agent, or of the trace-root LLM call", httpUnderDataWrite},
			{"uc14-ingest-llm", "an LLM call inside ingest.run with no agent gives the synthesized turn of the trace", llmInIngest},
			{"uc14-siblings", "two sibling agents under a CHAIN with usage, in a step: each turn has its own usage, tools and items, and the CHAIN lends none", siblingAgents},
		} {
			t.Run(c.name, func(t *testing.T) { c.run(t, newPlain(t, s, c.label)) })
		}
	})
}

// operationRefs lists the span refs of the operations.
func operationRefs(ops []harness.Operation) []string {
	return harness.Pluck(ops, func(o harness.Operation) string { return o.Span.SpanRef })
}

func agentsWithoutKeys(t *testing.T, p plain) {
	p.send(t, harness.AgentsInSteps(1, false)...)
	turns := p.turns(t, 1)
	// Rule 2: the outermost agent, earliest first; the other agents are no turn of their own.
	for _, turn := range turns {
		harness.Equal(t, "step of a turn is null", turn.Step.IsNull(), true)
	}
	var calls []harness.ToolCall
	var ops []harness.Operation
	for _, turn := range turns {
		calls = append(calls, turn.ToolCalls...)
		ops = append(ops, turn.OutsideTool.Operations...)
	}
	var ids, refs []string
	for _, c := range calls {
		ids = append(ids, c.ID)
		for _, i := range c.ContextItems {
			refs = append(refs, i.Ref)
		}
		ops = append(ops, c.Activity.Operations...)
	}
	slices.Sort(ids)
	slices.Sort(refs)
	want := []string{harness.SpanOf(3), harness.SpanOf(7), harness.SpanOf(12)}
	slices.Sort(want)
	harness.Equal(t, "tool calls", ids, want)
	harness.Equal(t, "items", refs, []string{"c-1", "c-2", "c-3"})
	// The HTTP call under the first tool is the operation of the turn that owns it.
	if !slices.Contains(operationRefs(ops), p.ref(1, 4)) {
		t.Errorf("operations %v do not hold the HTTP call %s", operationRefs(ops), p.ref(1, 4))
	}
	harness.Equal(t, "spans with a step or pipeline", harness.One[int](t,
		`select count(*)::int from span where environment_id = $1 and (step_kind is not null or pipeline_ref is not null)`, p.tenant.EnvironmentID), 0)
}

func rootTurns(t *testing.T, p plain) {
	p.send(t, harness.LLMSpan(harness.SpanOptions{Trace: 1, Span: 1}, 7, 8))
	p.send(t, harness.HTTPSpan(harness.SpanOptions{Trace: 2, Span: 2}))
	turns := p.turns(t, 1)
	if len(turns) != 1 {
		t.Fatalf("%d turns, want 1", len(turns))
	}
	harness.Equal(t, "turn", [2]any{derefInt(turns[0].TokensIn), turns[0].Step.IsNull()}, [2]any{7, true})
	harness.Equal(t, "turns of the HTTP trace", len(p.turns(t, 2)), 0)
}

func chainWithStep(t *testing.T, p plain) {
	p.send(t,
		harness.ChainSpan(harness.SpanOptions{Trace: 1, Span: 1, From: 0, To: 5000, Attributes: []harness.KeyValue{harness.Attribute("session.id", "chat-1")}}, 0, 0),
		harness.StepSpan(harness.StepOptions{Name: "ocr", Trace: 1, Span: 2, Parent: 1, From: 100, To: 4000}),
		harness.LLMSpan(harness.SpanOptions{Trace: 1, Span: 3, Parent: 2, From: 200, To: 3000}, 11, 12),
	)
	turns := p.turns(t, 1)
	if len(turns) != 1 {
		t.Fatalf("%d turns, want 1", len(turns))
	}
	turn := turns[0]
	step := harness.Deref(t, turn.Step.Value, "step of the turn").StepName
	harness.Equal(t, "turn", [3]any{derefInt(turn.TokensIn), step, turn.Conversation.Value != nil}, [3]any{11, "ocr", true})
}

func httpInStep(t *testing.T, p plain) {
	p.send(t,
		harness.AgentSpan("chat", harness.SpanOptions{Trace: 1, Span: 1, From: 0, To: 5000, Attributes: []harness.KeyValue{harness.Attribute("gen_ai.conversation.id", "conv-1")}}),
		harness.ToolSpan("upload", harness.SpanOptions{Trace: 1, Span: 2, Parent: 1, From: 100, To: 4000}),
		harness.StepSpan(harness.StepOptions{Name: "ocr", Trace: 1, Span: 3, Parent: 2, From: 200, To: 3000}),
		harness.HTTPSpan(harness.SpanOptions{Trace: 1, Span: 4, Parent: 3, From: 300, To: 400}),
	)
	turn := harness.First(t, p.turns(t, 1), "turns")
	harness.Equal(t, "turn", turn.Span.SpanRef, p.ref(1, 1))
	upload := harness.Find(t, turn.ToolCalls, "upload", func(c harness.ToolCall) bool { return c.ID == harness.SpanOf(2) })
	harness.Equal(t, "operations of the upload", operationRefs(upload.Activity.Operations), []string{p.ref(1, 4)})
}

func httpUnderDataWrite(t *testing.T, p plain) {
	p.send(t,
		harness.AgentSpan("writer", harness.SpanOptions{Trace: 1, Span: 1, From: 0, To: 5000}),
		harness.DataWriteSpan(harness.SpanOptions{Trace: 1, Span: 2, Parent: 1, From: 100, To: 4000}),
		harness.HTTPSpan(harness.SpanOptions{Trace: 1, Span: 3, Parent: 2, From: 200, To: 300}),
	)
	p.send(t,
		harness.LLMSpan(harness.SpanOptions{Trace: 2, Span: 11, From: 0, To: 5000}, 1, 2),
		harness.DataWriteSpan(harness.SpanOptions{Trace: 2, Span: 12, Parent: 11, From: 100, To: 4000}),
		harness.HTTPSpan(harness.SpanOptions{Trace: 2, Span: 13, Parent: 12, From: 200, To: 300}),
	)
	first, second := harness.First(t, p.turns(t, 1), "turns of trace 1"), harness.First(t, p.turns(t, 2), "turns of trace 2")
	harness.Equal(t, "turn of the agent", first.Span.SpanRef, p.ref(1, 1))
	harness.Equal(t, "operations of the agent turn", operationRefs(first.OutsideTool.Operations), []string{p.ref(1, 3)})
	harness.Equal(t, "turn of the LLM call", second.Span.SpanRef, p.ref(2, 11))
	harness.Equal(t, "operations of the LLM turn", operationRefs(second.OutsideTool.Operations), []string{p.ref(2, 13)})
}

func llmInIngest(t *testing.T, p plain) {
	p.send(t,
		harness.NewSpan(harness.SpanOptions{Name: "ingest.run", Trace: 1, Span: 1, From: 0, To: 5000, Attributes: []harness.KeyValue{harness.Attribute("ctxflow.ingest.operation", "run")}}),
		harness.LLMSpan(harness.SpanOptions{Trace: 1, Span: 2, Parent: 1, From: 100, To: 4000}, 5, 6),
	)
	turns := p.turns(t, 1)
	if len(turns) != 1 {
		t.Fatalf("%d turns, want 1", len(turns))
	}
	harness.Equal(t, "turn", [2]any{derefInt(turns[0].TokensIn), turns[0].Conversation.IsNull()}, [2]any{5, true})
}

func siblingAgents(t *testing.T, p plain) {
	p.send(t,
		harness.StepSpan(harness.StepOptions{Name: "fan", Trace: 1, Span: 1, From: 0, To: 9000}),
		harness.ChainSpan(harness.SpanOptions{Trace: 1, Span: 2, Parent: 1, From: 50, To: 8000}, 100, 100),
		harness.AgentSpan("a", harness.SpanOptions{Trace: 1, Span: 3, Parent: 2, From: 100, To: 3000}),
		harness.LLMSpan(harness.SpanOptions{Trace: 1, Span: 4, Parent: 3, From: 200, To: 2900}, 7, 1),
		harness.RetrievalSpan("search", harness.SpanOptions{Trace: 1, Span: 5, Parent: 3, From: 300, To: 400}, []string{"c-1"}, []string{strings.Repeat("a", 64)}),
		harness.AgentSpan("b", harness.SpanOptions{Trace: 1, Span: 6, Parent: 2, From: 3500, To: 7500}),
		harness.LLMSpan(harness.SpanOptions{Trace: 1, Span: 7, Parent: 6, From: 3600, To: 7400}, 3, 1),
	)
	turns := p.turns(t, 1)
	type summary struct {
		Ref    string
		Tokens int
		Step   string
	}
	got := make([]summary, len(turns))
	items := make([][]string, len(turns))
	for i, turn := range turns {
		step := harness.Deref(t, turn.Step.Value, "step of the turn").StepName
		got[i] = summary{turn.Span.SpanRef, derefInt(turn.TokensIn), step}
		items[i] = []string{}
		for _, c := range turn.ToolCalls {
			for _, item := range c.ContextItems {
				items[i] = append(items[i], item.Ref)
			}
		}
	}
	harness.Equal(t, "turns", got, []summary{{p.ref(1, 3), 7, "fan"}, {p.ref(1, 6), 3, "fan"}})
	harness.Equal(t, "items of the turns", items, [][]string{{"c-1"}, {}})
	var tools []string
	for _, c := range harness.First(t, turns, "turns").ToolCalls {
		tools = append(tools, c.ID)
	}
	slices.Sort(tools)
	harness.Equal(t, "tool calls of the first turn", tools, []string{harness.SpanOf(5)})
}
