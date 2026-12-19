//go:build integration

package projection

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

func (p *stepsSuite) nestedPipelines(t *testing.T) {
	tenant := harness.SeedTenant(t, "pl-uc11")
	pl := func(id, name, parent string) *harness.Pipeline {
		return &harness.Pipeline{ID: id, Name: name, Parent: parent}
	}
	step := func(name string, trace, span int, pipeline *harness.Pipeline) harness.OTLPSpan {
		return harness.StepSpan(harness.StepOptions{Name: name, Trace: trace, Span: span, Pipeline: pipeline})
	}
	// Same trace: the inner run names the outer one as its parent.
	harness.IngestSpans(t, p.s, tenant,
		harness.StepSpan(harness.StepOptions{Name: "outer", Trace: 1, Span: 1, From: 0, To: 5000, Pipeline: pl("o-1", "outer", "")}),
		harness.StepSpan(harness.StepOptions{Name: "inner", Trace: 1, Span: 2, Parent: 1, From: 100, To: 900, Pipeline: pl("i-1", "inner", "o-1")}),
	)
	// Two traces, two requests: the child first, then the parent; and the other way round.
	harness.IngestSpans(t, p.s, tenant, step("child", 2, 3, pl("c-2", "", "o-2")))
	harness.IngestSpans(t, p.s, tenant, step("parent", 3, 4, pl("o-2", "late parent", "")))
	harness.IngestSpans(t, p.s, tenant, step("parent", 4, 5, pl("o-3", "", "")))
	harness.IngestSpans(t, p.s, tenant, step("child", 5, 6, pl("c-3", "", "o-3")))

	steps := harness.StepsOf(t, tenant)
	harness.Equal(t, "parent span of inner", harness.Find(t, steps, "step inner", func(s harness.StepRow) bool { return s.Name == "inner" }).ParentSpanRef, new(harness.SpanOf(1)))
	harness.Equal(t, "parent span of outer", harness.Find(t, steps, "step outer", func(s harness.StepRow) bool { return s.Name == "outer" }).ParentSpanRef, (*string)(nil))
	runs := runsByRef(t, p.s, tenant)
	for _, link := range [][2]string{{"i-1", "o-1"}, {"c-2", "o-2"}, {"c-3", "o-3"}} {
		harness.Equal(t, "parent of "+link[0], harness.RunRefd(t, runs, link[0]).ParentRef, new(link[1]))
	}
	harness.Equal(t, "parent of o-1", harness.RunRefd(t, runs, "o-1").ParentRef, (*string)(nil))

	p.ingestRunDocumentChunk(t, tenant)
}

// ingestRunDocumentChunk checks ingest.run > ingest.document > ingest.chunk: two steps without artifacts and one with.
func (p *stepsSuite) ingestRunDocumentChunk(t *testing.T, tenant harness.Tenant) {
	op := func(name string) harness.KeyValue { return harness.Attribute("ctxflow.ingest.operation", name) }
	harness.IngestSpans(t, p.s, tenant,
		harness.NewSpan(harness.SpanOptions{
			Name: "ingest.run", Trace: 6, Span: 10, From: 0, To: 9000,
			Attributes: []harness.KeyValue{op("run")},
		}),
		harness.NewSpan(harness.SpanOptions{
			Name: "ingest.document", Trace: 6, Span: 11, Parent: 10, From: 100, To: 8000,
			Attributes: []harness.KeyValue{op("document"), harness.Attribute("ctxflow.source_id", "doc-7")},
		}),
		harness.NewSpan(harness.SpanOptions{
			Name: "ingest.chunk", Trace: 6, Span: 12, Parent: 11, From: 200, To: 900,
			Attributes: []harness.KeyValue{
				op("chunk"), harness.Attribute("ctxflow.source_id", "doc-7"),
				harness.StringList("ctxflow.chunks.ids", []string{"k-1"}),
				harness.StringList("ctxflow.chunks.text_hashes", []string{harness.HexHash("e")}),
			},
		}),
	)
	type stepParent struct {
		Name   string
		Parent *string
	}
	var ingest []stepParent
	for _, st := range harness.StepsOf(t, tenant) {
		if st.TraceRef == harness.TraceOf(6) {
			ingest = append(ingest, stepParent{st.Name, st.ParentSpanRef})
		}
	}
	harness.Equal(t, "ingest steps", ingest, []stepParent{
		{"ingest.run", nil}, {"ingest.document", new(harness.SpanOf(10))}, {"ingest.chunk", new(harness.SpanOf(11))},
	})
	edges := harness.EdgesOfTrace(harness.EdgesOf(t, tenant), harness.TraceOf(6))
	for _, e := range edges {
		if e.Step != "ingest.chunk" {
			t.Errorf("an edge of a step with no artifacts: %+v", e)
		}
	}
	harness.Equal(t, "shape of ingest.chunk", harness.ShapeOf(edges, "ingest.chunk"), harness.StepShape{Inputs: 1, Outputs: 1})
}

func (p *stepsSuite) turnPerAgent(t *testing.T) {
	tenant := harness.SeedTenant(t, "pl-uc12")
	cred := harness.OwnerCredential(t, tenant)
	harness.IngestSpans(t, p.s, tenant, harness.AgentsInSteps(1, true)...)
	turnRef := func(span int) string { return harness.TraceOf(1) + "-" + harness.SpanOf(span) }
	turns := []harness.TurnDetail{
		harness.TurnOf(t, p.s, cred, tenant, turnRef(2)),
		harness.TurnOf(t, p.s, cred, tenant, turnRef(6)),
		harness.TurnOf(t, p.s, cred, tenant, turnRef(11)),
	}
	// Each agent turn runs in its step, with its own tokens; tool calls and items are on their own turn.
	var steps []string
	var tools [][]string
	for _, turn := range turns {
		step := harness.Deref(t, turn.Step, "step of "+turn.Ref)
		steps = append(steps, fmt.Sprintf("%s/%s/%s", step.StepName, tokenText(turn.TokensIn), tokenText(turn.TokensOut)))
		var calls []string
		for _, c := range turn.ToolCalls {
			refs := make([]string, len(c.ContextItems))
			for i, item := range c.ContextItems {
				refs[i] = item.Ref
			}
			calls = append(calls, c.ToolName+":"+strings.Join(refs, ","))
		}
		tools = append(tools, calls)
		harness.Equal(t, "operations outside a tool of "+turn.Ref, len(turn.OutsideTool.Operations), 0)
	}
	harness.Equal(t, "steps and tokens", steps, []string{"extract/10/20", "extract/3/4", "answer/-/-"})
	harness.Equal(t, "tool calls per turn", tools, [][]string{{"search:c-1,c-2"}, {"lookup:"}, {"search:c-3"}})
	// an HTTP call under a tool is the tool's and its turn's; one in the step outside the agents has no turn.
	harness.Equal(t, "operations of the tool of the researcher",
		len(harness.First(t, turns[0].ToolCalls, "tool calls").Activity.Operations), 1)

	run := harness.RunDetailOf(t, p.s, cred, tenant, "p-1")
	// The step lists the HTTP calls that belong to no turn: the one outside the agents (span 9). The one under the
	// tool of the researcher (span 4) is that turn's.
	var calls []string
	for _, c := range harness.Find(t, run.Steps, "step extract", func(s harness.RunStep) bool { return s.Name == "extract" }).Calls {
		calls = append(calls, c.Span.SpanRef)
	}
	slices.Sort(calls)
	harness.Equal(t, "calls of extract", calls, []string{harness.StableRef(tenant.EnvironmentID, harness.TraceOf(1), harness.SpanOf(9))})
	p.traceTurns(t, tenant, cred, []string{turnRef(2), turnRef(6), turnRef(11)})
}

// tokenText is a token count, or "-" when the turn has none.
func tokenText(n *int) string {
	if n == nil {
		return "-"
	}
	return strconv.Itoa(*n)
}

// traceDetail is the part of a trace detail that lists its turns.
type traceDetail struct {
	Links struct {
		Turns []struct {
			Ref             string  `json:"ref"`
			ConversationRef *string `json:"conversationRef"`
		} `json:"turns"`
	} `json:"links"`
}

// traceTurns checks that the trace has exactly the agent turns (no trace-root turn), all in the conversation conv-1.
func (p *stepsSuite) traceTurns(t *testing.T, tenant harness.Tenant, cred harness.Credential, want []string) {
	detail := harness.OK[traceDetail](t, harness.Get(t, p.s, cred, tenant.API()+"/traces/"+harness.StableRef(tenant.EnvironmentID, harness.TraceOf(1))))
	var refs, conversations []string
	for _, turn := range detail.Links.Turns {
		refs = append(refs, turn.Ref)
		conversations = append(conversations, harness.Deref(t, turn.ConversationRef, "conversationRef of "+turn.Ref))
	}
	slices.Sort(refs)
	slices.Sort(want)
	harness.Equal(t, "turns of the trace", refs, want)
	conversation := harness.StableRef(tenant.EnvironmentID, "conv-1")
	harness.Equal(t, "conversations of the turns", conversations, []string{conversation, conversation, conversation})
}
