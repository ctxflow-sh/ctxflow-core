//go:build integration

// Package projection tests how the spans the SDKs write (steps, pipelines, artifacts, agent turns) become rows and
// runs: POST /v1/traces, then the span rows read as the superuser and the runs the API lists. Written from the SDK
// spec (the ctxflow.step.* and ctxflow.pipeline.* keys).
package projection

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

type stepsSuite struct {
	s *harness.Server
}

func TestSteps(t *testing.T) {
	p := &stepsSuite{s: harness.StartServer(t)}
	t.Run("the golden of the SDK pipeline scenario and the shapes of split, merge and embed, a failed ocr with its retry", p.golden)
	t.Run("own spans: extract 1 to 3, merge 3 to 1, embed by pairs, an ocr that fails after declaring an output and is retried", p.ownSpans)
	t.Run("a decimal count in the derivation is refused (400), a whole double is read as an integer", p.decimalCount)
	t.Run("CRM sync: dedup 3 to 2 drops one input; a record declared by a step and written by data.write is one artifact with two versions; a failed step fails the run, a retried one does not", p.crmSync)
	t.Run("an input nobody produces has no output row and no step is invented; an LLM call and an HTTP call in a step without an agent belong to the synthesized turn of the trace", p.inputNobodyProduces)
	t.Run("nested pipelines in one trace, across traces in any arrival order, steps in steps, and ingest.run > ingest.document > ingest.chunk", p.nestedPipelines)
	t.Run("a turn per agent inside each step, with its step; tool calls, items, tokens and operations on their own turn", p.turnPerAgent)
	t.Run("an outer agent that contains a step turn sums only its own LLM calls: neither a CHAIN's aggregate nor its own aggregate includes the step's tokens", p.outerAgentUsage)
	t.Run("malformed lists are left out and listed, attempt 0 is no attempt, a list over the limit is dropped and the truncation is kept", p.malformedLists)
	t.Run("the arrival order changes nothing: a child pipeline resolves its parent and a retry pair supersedes the failed attempt, by natural keys", p.arrivalOrder)
	t.Run("an attempt above the integer column range is left out and listed in declared.ignored; the largest one fits", p.attemptRange)
}

// ignoredOf is the keys the ingest left out, as the environment counts them, as JSON text.
func ignoredOf(t testing.TB, tenant harness.Tenant) string {
	t.Helper()
	return harness.One[string](t, `select coalesce(ignored_attributes::text, '{}') from environment where id = $1`, tenant.EnvironmentID)
}

// attemptsOf lists "attempt/status" of the steps with the name, in trace order; a step with no attempt is "-".
func attemptsOf(steps []harness.StepRow, name string) []string {
	var out []string
	for _, st := range steps {
		if st.Name == name {
			out = append(out, attemptText(st.Attempt)+"/"+st.Status)
		}
	}
	return out
}

func attemptText(attempt *int32) string {
	if attempt == nil {
		return "-"
	}
	return fmt.Sprint(*attempt)
}

// runsByRef lists the runs of the environment as the API gives them, sorted by ref.
func runsByRef(t testing.TB, s *harness.Server, tenant harness.Tenant) []harness.PipelineRun {
	t.Helper()
	runs := harness.PipelineRuns(t, s, harness.OwnerCredential(t, tenant), tenant, "limit=50").Items
	slices.SortFunc(runs, func(a, b harness.PipelineRun) int { return strings.Compare(a.Ref, b.Ref) })
	return runs
}

// page is a declared page artifact with a hash made of its number.
func page(n int) harness.StepArtifact {
	return harness.StepArtifact{Kind: "page", ID: fmt.Sprintf("pg-%d", n), Hash: fmt.Sprintf("h%d", n)}
}

func (p *stepsSuite) golden(t *testing.T) {
	tenant := harness.SeedTenant(t, "pl-uc8")
	replay := harness.ReplayGolden(t, harness.ReadGolden(t, "pipeline"))
	harness.IngestOK(t, p.s, tenant.Secret, replay.Body)

	// every C8 key reached the ledger; none was counted as unknown.
	ignored := ignoredOf(t, tenant)
	for _, prefix := range []string{"ctxflow.step", "ctxflow.pipeline"} {
		if strings.Contains(ignored, prefix) {
			t.Errorf("ignored attributes hold %s: %s", prefix, ignored)
		}
	}
	stored := harness.One[int](t, `select count(*)::int from evidence_event
		where environment_id = $1 and payload::text like '%ctxflow.step.output_derived_counts%'`, tenant.EnvironmentID)
	harness.Equal(t, "events that carry a derivation", stored, 1)

	steps := harness.StepsOf(t, tenant)
	names := make([]string, len(steps))
	for i, st := range steps {
		names[i] = fmt.Sprintf("%s/%s/%s", st.Name, attemptText(st.Attempt), st.Status)
	}
	slices.Sort(names)
	harness.Equal(t, "steps", names, []string{
		"data.write/-/ok", "embed/-/ok", "fetch/-/ok", "lookup/-/ok", "merge/-/ok", "ocr/1/failed", "ocr/2/ok",
		"only-step/-/ok", "outside/-/ok", "split/-/ok",
	})
	// The step outside the crm-sync run names no pipeline; the child run names the outer one as its parent.
	harness.Equal(t, "pipeline of outside", harness.Deref(t, harness.Find(t, steps, "step outside", func(s harness.StepRow) bool { return s.Name == "outside" }).PipelineRef, "pipeline_ref"), "adhoc-1")
	child := harness.Find(t, steps, "step lookup", func(s harness.StepRow) bool { return s.Name == "lookup" })
	harness.Equal(t, "pipeline of lookup", harness.Deref(t, child.PipelineRef, "pipeline_ref"), "crm-sync-1-enrich")
	harness.Equal(t, "parent pipeline of lookup", harness.Deref(t, child.ParentPipelineRef, "parent_pipeline_ref"), "crm-sync-1")
	// `fetch` runs inside `lookup`.
	lookupSpan := replay.SpanID("000000000000000d")
	harness.Equal(t, "parent span of fetch", harness.Deref(t, harness.Find(t, steps, "step fetch", func(s harness.StepRow) bool { return s.Name == "fetch" }).ParentSpanRef, "parent_span_ref"), lookupSpan)

	p.goldenEdges(t, tenant)

	// The agent span inside `lookup` is an agent turn, a child of that step. (SDK spans carry `ctxflow.agent.*` only,
	// so the turn is read from those keys.)
	agents := harness.Rows[string](t, `select parent_span_id from span where environment_id = $1 and turn_kind = 'agent'`, tenant.EnvironmentID)
	harness.Equal(t, "parents of the agent turns", agents, []string{lookupSpan})

	// The retried ocr and the child run: the run is ok.
	runs := runsByRef(t, p.s, tenant)
	harness.Equal(t, "status of crm-sync-1", harness.RunRefd(t, runs, "crm-sync-1").Status, "ok")
	enrich := harness.RunRefd(t, runs, "crm-sync-1-enrich")
	harness.Equal(t, "parent of the child run", harness.Deref(t, enrich.ParentRef, "parentRef"), "crm-sync-1")
}

// goldenEdges checks the edges of the golden: embed derives by pairs, split by default, the failed ocr keeps its lists.
func (p *stepsSuite) goldenEdges(t *testing.T, tenant harness.Tenant) {
	edges := harness.EdgesOf(t, tenant)
	harness.Equal(t, "shape of embed", harness.ShapeOf(edges, "embed"), harness.StepShape{Inputs: 3, Outputs: 3, Pairs: 3})
	harness.Equal(t, "shape of split", harness.ShapeOf(edges, "split"), harness.StepShape{Inputs: 1, Outputs: 3})
	harness.Equal(t, "shape of merge", harness.ShapeOf(edges, "merge"), harness.StepShape{Inputs: 3, Outputs: 1})
	var pairs []string
	for _, e := range edges {
		if e.Step == "embed" && e.Input != "" && e.Output != "" {
			pairs = append(pairs, e.Input+">"+e.Output)
		}
	}
	slices.Sort(pairs)
	harness.Equal(t, "pairs of embed", pairs, []string{"chunk:c1>chunk:c1", "chunk:c2>chunk:c2", "chunk:c3>chunk:c3"})
	// The failed ocr kept its input and the output it declared; its retry worked on the same input.
	var kept []string
	for _, e := range edges {
		if e.Step == "ocr" && e.Attempt != nil && *e.Attempt == 1 {
			kept = append(kept, cmp.Or(e.Input, e.Output))
		}
	}
	slices.Sort(kept)
	if len(kept) != 2 || !regexp.MustCompile(`^plain:0ccb`).MatchString(kept[0]) || kept[1] != "plain:partial text of the first page" {
		t.Errorf("edges of the failed ocr: %v", kept)
	}
}

func (p *stepsSuite) ownSpans(t *testing.T) {
	tenant := harness.SeedTenant(t, "pl-uc8b")
	pipeline := &harness.Pipeline{ID: "pdf-1", Name: "pdf"}
	pages := []harness.StepArtifact{page(1), page(2), page(3)}
	text := func(hash string) []harness.StepArtifact {
		return []harness.StepArtifact{{Kind: "text", ID: "t-1", Hash: hash}}
	}
	harness.IngestSpans(t, p.s, tenant,
		harness.StepSpan(harness.StepOptions{
			Name: "extract", Trace: 1, Span: 1, Pipeline: pipeline,
			Inputs: []harness.StepArtifact{{Kind: "pdf", ID: "file-1", Hash: "f1"}}, Outputs: pages,
		}),
		harness.StepSpan(harness.StepOptions{
			Name: "ocr", Trace: 2, Span: 2, Attempt: 1, Failed: true, Pipeline: pipeline,
			Inputs: pages[:1], Outputs: text("x1"),
		}),
		harness.StepSpan(harness.StepOptions{
			Name: "ocr", Trace: 3, Span: 3, Attempt: 2, From: 2000, To: 3000, Pipeline: pipeline,
			Inputs: pages[:1], Outputs: text("x2"),
		}),
		harness.StepSpan(harness.StepOptions{
			Name: "merge", Trace: 4, Span: 4, Pipeline: pipeline, Inputs: pages,
			Outputs: []harness.StepArtifact{{Kind: "doc", ID: "d-1", Hash: "m1"}},
		}),
		harness.StepSpan(harness.StepOptions{
			Name: "embed", Trace: 5, Span: 5, Pipeline: pipeline, Inputs: pages, Outputs: pages,
			Derived: [][]int{{0}, {1}, {2}},
		}),
	)
	edges := harness.EdgesOf(t, tenant)
	harness.Equal(t, "shape of extract", harness.ShapeOf(edges, "extract"), harness.StepShape{Inputs: 1, Outputs: 3})
	harness.Equal(t, "shape of merge", harness.ShapeOf(edges, "merge"), harness.StepShape{Inputs: 3, Outputs: 1})
	harness.Equal(t, "shape of embed", harness.ShapeOf(edges, "embed"), harness.StepShape{Inputs: 3, Outputs: 3, Pairs: 3})
	// the failed attempt keeps its input and its declared output; two attempts, two steps.
	harness.Equal(t, "attempts of ocr", attemptsOf(harness.StepsOf(t, tenant), "ocr"), []string{"1/failed", "2/ok"})
	harness.Equal(t, "shape of the failed ocr", harness.ShapeOf(harness.EdgesOfTrace(edges, harness.TraceOf(2)), "ocr"),
		harness.StepShape{Inputs: 1, Outputs: 1})
}

func (p *stepsSuite) decimalCount(t *testing.T) {
	tenant := harness.SeedTenant(t, "pl-uc8c")
	span := func(count float64) harness.OTLPSpan {
		return harness.NewSpan(harness.SpanOptions{Name: "step derive", Trace: 1, Span: 1, Attributes: []harness.KeyValue{
			harness.Attribute("ctxflow.step.name", "derive"),
			harness.StringList("ctxflow.step.input_ids", []string{"a", "b"}),
			harness.StringList("ctxflow.step.input_kinds", []string{"page", "page"}),
			harness.StringList("ctxflow.step.input_basis", []string{"declared", "declared"}),
			harness.StringList("ctxflow.step.output_ids", []string{"o"}),
			harness.StringList("ctxflow.step.output_kinds", []string{"chunk"}),
			harness.StringList("ctxflow.step.output_basis", []string{"declared"}),
			harness.DoubleList("ctxflow.step.output_derived_counts", []float64{count}),
			harness.IntList("ctxflow.step.output_derived_from", []int{1}),
		}})
	}
	refused := harness.PostTraces(t, p.s, tenant.Secret, harness.RequestBody("svc", span(1.5)))
	harness.Equal(t, "status of a decimal count", refused.Status, 400)
	harness.IngestSpans(t, p.s, tenant, span(1.0))
	harness.Equal(t, "shape of derive", harness.ShapeOf(harness.EdgesOf(t, tenant), "derive"), harness.StepShape{Inputs: 2, Outputs: 1, Pairs: 1})
}

// unpairedInputs lists the inputs of the step that no derivation pair names.
func unpairedInputs(edges []harness.EdgeRow, step string) []string {
	paired := map[string]bool{}
	for _, e := range edges {
		if e.Step == step && e.Output != "" {
			paired[e.Input] = true
		}
	}
	var out []string
	for _, e := range edges {
		if e.Step == step && e.Output == "" && e.Input != "" && !paired[e.Input] {
			out = append(out, e.Input)
		}
	}
	return out
}

func (p *stepsSuite) crmSync(t *testing.T) {
	tenant := harness.SeedTenant(t, "pl-uc9")
	pipeline := &harness.Pipeline{ID: "crm-sync", Name: "crm-sync"}
	record := func(n int) harness.StepArtifact {
		return harness.StepArtifact{Kind: "record", ID: fmt.Sprintf("crm/100%d", n)}
	}
	golden := func(id, hash string) harness.StepArtifact {
		return harness.StepArtifact{Kind: "golden", ID: id, Hash: hash}
	}
	write := func(trace, span int, at, version string) map[string]any {
		return harness.PipelineBody(harness.PipelineSpan{
			Name: "data.write", Service: "crm", Trace: trace, Span: span, At: at,
			Record: &harness.RecordWrite{Source: "crm", IDs: []string{"1003"}, Versions: []string{version}},
		})
	}
	harness.IngestOK(t, p.s, tenant.Secret, write(1, 1, "08:00:00", "8"))
	harness.IngestSpans(t, p.s, tenant,
		harness.StepSpan(harness.StepOptions{
			Name: "dedup", Trace: 2, Span: 2, At: "09:00:00", From: 0, To: 1000, Pipeline: pipeline,
			Inputs: []harness.StepArtifact{record(1), record(2), record(3)}, Outputs: []harness.StepArtifact{golden("g-1", "q1"), golden("g-2", "q2")},
			Derived: [][]int{{0}, {1}},
		}),
		harness.StepSpan(harness.StepOptions{
			Name: "push", Trace: 2, Span: 3, At: "09:00:00", From: 2000, To: 5000, Failed: true,
			Pipeline: pipeline, Inputs: []harness.StepArtifact{golden("g-1", "q1")},
		}),
	)
	harness.IngestOK(t, p.s, tenant.Secret, write(3, 4, "10:00:00", "9"))

	// the inputs of dedup that no pair names, when every output derives explicitly.
	harness.Equal(t, "inputs of dedup no pair names", unpairedInputs(harness.EdgesOf(t, tenant), "dedup"), []string{"record:crm/1003"})
	// two versions of one record (the one the step declared has no version).
	versions := harness.Rows[string](t, `
		select distinct case when r.version_label is not null then 'v:' || r.version_label
			when r.version_hash is not null then 'h:' || r.version_hash else '' end as version_key
		from span_artifact_ref r
		where r.environment_id = $1 and r.artifact_kind = 'record' and r.artifact_ref = 'crm/1003'
		order by 1`, tenant.EnvironmentID)
	harness.Equal(t, "versions of crm/1003", versions, []string{"", "v:8", "v:9"})

	// times from the steps, failed when a step failed and nothing retried it.
	run := harness.First(t, runsByRef(t, p.s, tenant), "runs")
	harness.Equal(t, "ref", run.Ref, "crm-sync")
	harness.Equal(t, "status", run.Status, "failed")
	harness.Equal(t, "open", run.Open, false)
	harness.Equal(t, "step count", run.StepCount, 2)
	started := harness.ParseTime(t, run.StartedAt)
	ended := harness.ParseTime(t, harness.Deref(t, run.EndedAt, "endedAt"))
	harness.Equal(t, "duration", ended.Sub(started), 5000*time.Millisecond)

	// A retried failure leaves the run ok: attempt 1 failed, attempt 2 ok, same input.
	retry := &harness.Pipeline{ID: "retry-run"}
	input := []harness.StepArtifact{{Kind: "page", ID: "pg-9"}}
	harness.IngestSpans(t, p.s, tenant,
		harness.StepSpan(harness.StepOptions{Name: "ocr", Trace: 4, Span: 5, Attempt: 1, Failed: true, Pipeline: retry, Inputs: input}),
		harness.StepSpan(harness.StepOptions{Name: "ocr", Trace: 4, Span: 6, Attempt: 2, From: 2000, To: 3000, Pipeline: retry, Inputs: input}),
	)
	harness.Equal(t, "status of retry-run", harness.RunRefd(t, runsByRef(t, p.s, tenant), "retry-run").Status, "ok")
}

func (p *stepsSuite) inputNobodyProduces(t *testing.T) {
	tenant := harness.SeedTenant(t, "pl-uc10")
	cred := harness.OwnerCredential(t, tenant)
	harness.IngestSpans(t, p.s, tenant,
		harness.StepSpan(harness.StepOptions{
			Name: "summarize", Trace: 1, Span: 1, Pipeline: &harness.Pipeline{ID: "audio-1"},
			Inputs:  []harness.StepArtifact{{Kind: "transcript", ID: "t-1", Hash: "tt"}},
			Outputs: []harness.StepArtifact{{Kind: "summary", ID: "s-1", Hash: "ss"}},
		}),
		harness.LLMSpan(harness.UsageOptions{Trace: 1, Span: 2, Parent: 1, From: 100, To: 800, TokensIn: 5, TokensOut: 6}),
		harness.HTTPSpan(harness.HTTPOptions{Trace: 1, Span: 3, Parent: 1, From: 200, To: 300}),
	)
	for _, e := range harness.EdgesOf(t, tenant) {
		if e.Output == "transcript:t-1@h:tt" {
			t.Errorf("an edge outputs the input nobody produced: %+v", e)
		}
	}
	steps := harness.StepsOf(t, tenant)
	if len(steps) != 1 || steps[0].Name != "summarize" {
		t.Errorf("steps: %+v, want only summarize", steps)
	}
	// The step has no agent: the trace goes through the rules of today, synthesized turn included.
	ref := harness.TraceOf(1) + "-" + harness.SpanOf(1)
	turn := harness.TurnOf(t, p.s, cred, tenant, ref)
	harness.Equal(t, "ref", turn.Ref, ref)
	harness.Equal(t, "tokens in", harness.Deref(t, turn.TokensIn, "tokensIn"), 5)
	var protocols []string
	for _, o := range turn.OutsideTool.Operations {
		protocols = append(protocols, o.Protocol)
	}
	harness.Equal(t, "operations outside a tool", protocols, []string{"http"})
}
