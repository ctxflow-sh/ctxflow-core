//go:build integration

package projection

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

func (p *stepsSuite) outerAgentUsage(t *testing.T) {
	tenant := harness.SeedTenant(t, "pl-uc12-usage")
	cred := harness.OwnerCredential(t, tenant)
	// shape is a trace with a CHAIN above an outer agent that holds a step with an inner agent, each with an LLM call.
	shape := func(trace, chainTokens, agentTokens int) []harness.OTLPSpan {
		var agentAttrs []harness.KeyValue
		if agentTokens != 0 {
			agentAttrs = []harness.KeyValue{
				harness.Attribute("gen_ai.usage.input_tokens", agentTokens), harness.Attribute("gen_ai.usage.output_tokens", agentTokens),
			}
		}
		at := func(span, parent, from, to int) harness.SpanOptions {
			return harness.SpanOptions{Trace: trace, Span: span, Parent: parent, From: from, To: to}
		}
		outer := at(2, 1, 100, 4900)
		outer.Attributes = agentAttrs
		return []harness.OTLPSpan{
			harness.ChainSpan(harness.UsageOptions{SpanOptions: at(1, 0, 0, 5000), TokensIn: chainTokens, TokensOut: chainTokens}),
			harness.AgentSpan(harness.AgentOptions{SpanOptions: outer, Agent: "outer"}),
			harness.LLMSpan(harness.UsageOptions{SpanOptions: at(3, 2, 200, 800), TokensIn: 10, TokensOut: 10}),
			harness.StepSpan(harness.StepOptions{
				Name: "inner", Trace: trace, Span: 4, Parent: 2, From: 1000, To: 4000,
				Pipeline: &harness.Pipeline{ID: fmt.Sprintf("p-%d", trace), Name: "usage"},
			}),
			harness.AgentSpan(harness.AgentOptions{SpanOptions: at(5, 4, 1100, 3900), Agent: "inner"}),
			harness.LLMSpan(harness.UsageOptions{SpanOptions: at(6, 5, 1200, 3800), TokensIn: 7, TokensOut: 7}),
		}
	}
	// Trace 1: a CHAIN above the outer agent donates 100. Trace 2: the outer agent reports 17 itself.
	harness.IngestSpans(t, p.s, tenant, shape(1, 100, 0)...)
	harness.IngestSpans(t, p.s, tenant, shape(2, 0, 17)...)
	var got, want []string
	for _, c := range []struct{ trace, span, in, out int }{{1, 2, 10, 10}, {1, 5, 7, 7}, {2, 2, 10, 10}, {2, 5, 7, 7}} {
		ref := harness.TraceOf(c.trace) + "-" + harness.SpanOf(c.span)
		turn := harness.TurnOf(t, p.s, cred, tenant, ref)
		got = append(got, fmt.Sprintf("%s %s/%s", turn.Ref, tokenText(turn.TokensIn), tokenText(turn.TokensOut)))
		want = append(want, fmt.Sprintf("%s %d/%d", ref, c.in, c.out))
	}
	harness.Equal(t, "tokens of the turns", got, want)
}

func (p *stepsSuite) malformedLists(t *testing.T) {
	tenant := harness.SeedTenant(t, "pl-uc13c")
	harness.IngestSpans(t, p.s, tenant, harness.NewSpan(harness.SpanOptions{Name: "step bad", Trace: 1, Span: 1, Attributes: []harness.KeyValue{
		harness.Attribute("ctxflow.step.name", "bad"),
		harness.Attribute("ctxflow.step.attempt", 0),
		harness.StringList("ctxflow.step.input_ids", []string{"a", "b"}),
		harness.StringList("ctxflow.step.input_kinds", []string{"page"}),
		harness.StringList("ctxflow.step.output_ids", []string{"x", "y"}),
		harness.StringList("ctxflow.step.output_kinds", []string{"chunk", "chunk"}),
		harness.IntList("ctxflow.step.output_derived_counts", []int{1}),
		harness.IntList("ctxflow.step.output_derived_from", []int{0}),
	}}))
	bad := harness.First(t, harness.StepsOf(t, tenant), "steps")
	harness.Equal(t, "attempt", bad.Attempt, (*int32)(nil))
	harness.Equal(t, "declared", bad.Declared(), harness.StepDeclared{Ignored: []string{
		"ctxflow.step.input_kinds", "ctxflow.step.output_derived_counts", "ctxflow.step.output_derived_from",
	}})
	harness.Equal(t, "shape of bad", harness.ShapeOf(harness.EdgesOf(t, tenant), "bad"), harness.StepShape{Inputs: 2, Outputs: 2})

	// 10 001 ids: the request is accepted, the list is left out and counted, the truncation stays.
	many := make([]string, 10_001)
	for i := range many {
		many[i] = fmt.Sprintf("o-%d", i)
	}
	harness.IngestSpans(t, p.s, tenant, harness.NewSpan(harness.SpanOptions{Name: "step big", Trace: 2, Span: 2, Attributes: []harness.KeyValue{
		harness.Attribute("ctxflow.step.name", "big"),
		harness.StringList("ctxflow.step.input_ids", []string{"in-1"}),
		harness.StringList("ctxflow.step.output_ids", many),
		harness.Attribute("ctxflow.step.truncated", true),
	}}))
	big := harness.Find(t, harness.StepsOf(t, tenant), "step big", func(s harness.StepRow) bool { return s.Name == "big" })
	harness.Equal(t, "declared of big", big.Declared(), harness.StepDeclared{Truncated: true})
	harness.Equal(t, "shape of big", harness.ShapeOf(harness.EdgesOf(t, tenant), "big"), harness.StepShape{Inputs: 1})
	// The environment counts the dropped list in the background.
	harness.Eventually(t, 10*time.Second, func() (string, bool) {
		ignored := ignoredOf(t, tenant)
		return ignored, strings.Contains(ignored, "ctxflow.step.output_ids")
	})
}

// arrivalShape is what the order of arrival must not change: the runs and the attempts of ocr.
type arrivalShape struct {
	Runs     []string
	Attempts []string
}

func (p *stepsSuite) arrivalOrder(t *testing.T) {
	// requests are fresh spans on every call: the same four requests, one parent run and one child run.
	requests := func() [][]harness.OTLPSpan {
		child := func(name string, trace, span int, rest harness.StepOptions) []harness.OTLPSpan {
			rest.Name, rest.Trace, rest.Span = name, trace, span
			rest.Pipeline = &harness.Pipeline{ID: "child-run", Parent: "parent-run"}
			return []harness.OTLPSpan{harness.StepSpan(rest)}
		}
		doc := []harness.StepArtifact{{Kind: "doc", ID: "d-1", Hash: "dd"}}
		input := []harness.StepArtifact{{Kind: "page", ID: "pg-1"}}
		return [][]harness.OTLPSpan{
			{harness.StepSpan(harness.StepOptions{Name: "load", Trace: 1, Span: 1, Pipeline: &harness.Pipeline{ID: "parent-run"}, Outputs: doc})},
			child("split", 2, 2, harness.StepOptions{Inputs: doc}),
			child("ocr", 3, 3, harness.StepOptions{Attempt: 1, Failed: true, Inputs: input}),
			child("ocr", 3, 4, harness.StepOptions{Attempt: 2, From: 2000, To: 3000, Inputs: input}),
		}
	}
	shape := func(tenant harness.Tenant) arrivalShape {
		var s arrivalShape
		for _, r := range runsByRef(t, p.s, tenant) {
			s.Runs = append(s.Runs, fmt.Sprintf("%s parent=%s %s steps=%d", r.Ref, harness.TextOr(r.ParentRef, "-"), r.Status, r.StepCount))
		}
		// The failed attempt a retry took over: the run is ok and lists no step as failed.
		s.Attempts = attemptsOf(harness.StepsOf(t, tenant), "ocr")
		return s
	}
	forward := harness.SeedTenant(t, "pl-rev-a")
	for _, spans := range requests() {
		harness.IngestSpans(t, p.s, forward, spans...)
	}
	reverse := harness.SeedTenant(t, "pl-rev-b")
	reversed := requests()
	slices.Reverse(reversed)
	for _, spans := range reversed {
		harness.IngestSpans(t, p.s, reverse, spans...)
	}
	expected := shape(forward)
	harness.Equal(t, "runs", expected.Runs, []string{"child-run parent=parent-run ok steps=3", "parent-run parent=- ok steps=1"})
	harness.Equal(t, "attempts", expected.Attempts, []string{"1/failed", "2/ok"})
	harness.Equal(t, "the reverse order", shape(reverse), expected)
}

func (p *stepsSuite) attemptRange(t *testing.T) {
	tenant := harness.SeedTenant(t, "pl-attempt-max")
	harness.IngestSpans(t, p.s, tenant,
		harness.StepSpan(harness.StepOptions{Name: "big", Trace: 1, Span: 1, Attempt: 2_147_483_648}),
		harness.StepSpan(harness.StepOptions{Name: "max", Trace: 2, Span: 2, Attempt: 2_147_483_647}),
	)
	steps := harness.StepsOf(t, tenant)
	big := harness.Find(t, steps, "step big", func(s harness.StepRow) bool { return s.Name == "big" })
	harness.Equal(t, "attempt of big", big.Attempt, (*int32)(nil))
	harness.Equal(t, "declared of big", big.Declared(), harness.StepDeclared{Ignored: []string{"ctxflow.step.attempt"}})
	harness.Equal(t, "attempt of max", harness.Deref(t, harness.Find(t, steps, "step max", func(s harness.StepRow) bool { return s.Name == "max" }).Attempt, "attempt"), int32(2_147_483_647))
}
