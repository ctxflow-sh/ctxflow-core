//go:build integration

package analytics

import (
	"net/url"
	"slices"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// kindText is the kind of an artifact node, empty for a plain value.
func kindText(t testing.TB, n provNode) string {
	t.Helper()
	return harness.Deref(t, n.Kind, "kind of "+n.ID)
}

func (p *provenanceSuite) plainValue(t *testing.T) {
	tenant := harness.SeedTenant(t, "pv-uc15-plain")
	cred := harness.OwnerCredential(t, tenant)
	flow := &harness.Pipeline{ID: "flow", Name: "flow"}
	harness.IngestSpans(t, p.s, tenant,
		harness.StepSpan(harness.StepOptions{
			Name: "make", Trace: 1, Span: 1, From: 0, To: 1000, Pipeline: flow,
			Inputs:  []harness.StepArtifact{{Kind: "source", ID: "s-1"}},
			Outputs: []harness.StepArtifact{{Kind: "document", ID: "ref-1", Hash: harness.HexHash("1")}},
		}),
		// The next step names the document by its id only (a plain value).
		harness.StepSpan(harness.StepOptions{
			Name: "use", Trace: 1, Span: 2, From: 2000, To: 3000, Pipeline: flow,
			Inputs:  []harness.StepArtifact{{ID: "ref-1"}},
			Outputs: []harness.StepArtifact{{Kind: "vector", ID: "v-1"}},
		}),
	)
	// A plain value names no artifact (no matching by value): each walk stops at the step that holds it.
	for _, c := range []struct {
		query     string
		steps     []string
		artifacts []string
	}{
		{"start=artifact&kind=vector&ref=v-1&direction=backward", []string{"use"}, []string{":ref-1", "vector:v-1"}},
		{"start=artifact&kind=source&ref=s-1&direction=forward", []string{"make"}, []string{"document:ref-1", "source:s-1"}},
	} {
		graph := provenance(t, p.s, cred, tenant, c.query)
		var artifacts []string
		for _, n := range graph.nodesOf("artifact") {
			artifacts = append(artifacts, kindText(t, n)+":"+n.Ref)
		}
		slices.Sort(artifacts)
		harness.Equal(t, c.query+": steps", graph.stepNames(), c.steps)
		harness.Equal(t, c.query+": artifacts", artifacts, c.artifacts)
		harness.Equal(t, c.query+": bounds", graph.Bounds, provBounds{Depth: 6})
	}
}

// appCallsWindow is the day of the HTTP spans of the App calls tests.
var appCallsWindow = "from=" + harness.ScenarioDay + "T00:00:00.000Z&to=" + harness.Day(1) + "T00:00:00.000Z"

type appCallGroups struct {
	Items []struct {
		TargetTemplate *string `json:"targetTemplate"`
	} `json:"items"`
}

type appCallRows = harness.Page[struct {
	TraceID string `json:"traceId"`
}]

// appCallRowsPath is the path of the calls of one group of App calls (HTTP calls of service svc to api.example.test).
func appCallRowsPath(tenant harness.Tenant, template string) string {
	return tenant.API() + "/data/app-calls/calls?" + appCallsWindow + "&protocol=http&serviceName=svc&host=api.example.test&targetTemplate=" + url.QueryEscape(template)
}

func (p *provenanceSuite) appCalls(t *testing.T) {
	tenant := harness.SeedTenant(t, "pv-uc17")
	cred := harness.OwnerCredential(t, tenant)
	harness.IngestSpans(t, p.s, tenant,
		harness.StepSpan(harness.StepOptions{Name: "embed", Trace: 1, Span: 1, From: 0, To: 2000, Pipeline: &harness.Pipeline{ID: "emb", Name: "emb"}}),
		harness.HTTPSpanTo(harness.SpanOptions{Trace: 1, Span: 2, Parent: 1, From: 100, To: 300}, "/v1/in-step"),
	)
	harness.IngestSpans(t, p.s, tenant, harness.HTTPSpanTo(harness.SpanOptions{Trace: 2, Span: 3, From: 100, To: 300}, "/v1/loose"))
	// Windows read the arrival of a span: make it the event time, as for spans that arrive as they end.
	harness.Exec(t, `update span set received_at = coalesce(started_at, received_at) where environment_id = $1`, tenant.EnvironmentID)
	groups := harness.OK[appCallGroups](t, harness.Get(t, p.s, cred, tenant.API()+"/data/app-calls?"+appCallsWindow))
	var templates []string
	for _, g := range groups.Items {
		templates = append(templates, harness.Deref(t, g.TargetTemplate, "targetTemplate"))
	}
	harness.Equal(t, "App call groups", templates, []string{"/v1/loose"})
	for _, c := range []struct {
		template string
		found    int
	}{{"/v1/loose", 1}, {"/v1/in-step", 0}} {
		rows := harness.OK[appCallRows](t, harness.Get(t, p.s, cred, appCallRowsPath(tenant, c.template)))
		harness.Equal(t, "calls of "+c.template, len(rows.Items), c.found)
	}
	run := harness.First(t, harness.PipelineRuns(t, p.s, cred, tenant, "").Items, "runs")
	detail := harness.RunDetailOf(t, p.s, cred, tenant, run.Ref)
	var stepCalls [][]string
	for _, st := range detail.Steps {
		var calls []string
		for _, c := range st.Calls {
			calls = append(calls, harness.Deref(t, c.TargetTemplate, "targetTemplate"))
		}
		stepCalls = append(stepCalls, calls)
	}
	harness.Equal(t, "calls of the steps", stepCalls, [][]string{{"/v1/in-step"}})
	harness.Equal(t, "calls truncated", harness.First(t, detail.Steps, "steps").CallsTruncated, false)
}

func (p *provenanceSuite) appCallPaging(t *testing.T) {
	tenant := harness.SeedTenant(t, "pv-calls-us")
	cred := harness.OwnerCredential(t, tenant)
	const total = 9
	for n := 1; n <= total; n++ {
		harness.IngestSpans(t, p.s, tenant, harness.HTTPSpanTo(harness.SpanOptions{Trace: n, Span: n, From: 100, To: 300}, "/v1/same-ms"))
	}
	// Every row arrives in the same millisecond and differs only in microseconds.
	harness.Exec(t, `update span set received_at = '`+harness.ScenarioDay+` 12:00:00.123000+00'::timestamptz + (id % 100) * interval '1 microsecond'
		where environment_id = $1`, tenant.EnvironmentID)
	expected := harness.Rows[string](t, `select trace_id from span where environment_id = $1`, tenant.EnvironmentID)
	harness.Equal(t, "spans", len(expected), total)
	base := appCallRowsPath(tenant, "/v1/same-ms") + "&limit=2"
	var seen []string
	path := base
	for range 2 * total {
		rows := harness.OK[appCallRows](t, harness.Get(t, p.s, cred, path))
		for _, r := range rows.Items {
			seen = append(seen, r.TraceID)
		}
		if rows.NextCursor == nil {
			break
		}
		path = base + "&cursor=" + url.QueryEscape(*rows.NextCursor)
	}
	harness.Equal(t, "distinct rows", len(slices.Compact(slices.Sorted(slices.Values(seen)))), len(seen))
	harness.Equal(t, "rows", slices.Sorted(slices.Values(seen)), slices.Sorted(slices.Values(expected)))
}

func (p *provenanceSuite) turnInStep(t *testing.T) {
	tenant := harness.SeedTenant(t, "pv-turn-step")
	cred := harness.OwnerCredential(t, tenant)
	harness.IngestSpans(t, p.s, tenant, harness.AgentsInSteps(1, true)...)
	run := harness.First(t, harness.PipelineRuns(t, p.s, cred, tenant, "").Items, "runs")
	extract := harness.Find(t, harness.RunDetailOf(t, p.s, cred, tenant, run.Ref).Steps, "step extract", func(s harness.RunStep) bool { return s.Name == "extract" })
	var agents []string
	for _, turn := range extract.Turns {
		agents = append(agents, harness.Deref(t, turn.AgentName, "agentName"))
	}
	harness.Equal(t, "agents of extract", agents, []string{"researcher", "writer"})
	turn := harness.TurnOf(t, p.s, cred, tenant, harness.First(t, extract.Turns, "turns of extract").Ref)
	harness.Equal(t, "step of the turn", harness.Deref(t, turn.Step.Value, "step"), harness.StepContext{
		RunRef: run.Ref, RunName: new("agents"), StepName: "extract", StepStatus: "ok",
	})
	var tools []string
	for _, c := range turn.ToolCalls {
		tools = append(tools, c.ID)
	}
	harness.Equal(t, "tool calls", tools, []string{harness.SpanOf(3)})

	// A turn outside any step has none.
	outside := harness.SeedTenant(t, "pv-turn-outside")
	outsideCred := harness.OwnerCredential(t, outside)
	harness.IngestOK(t, p.s, outside.Secret, harness.ChunkReadBody("1", "09:00:00", []string{"c-1"}, []string{harness.HexHash("1")}))
	plainRef, _ := readTurnOf(t, p.s, outsideCred, outside, "1")
	harness.Equal(t, "step of a turn outside a step", harness.TurnOf(t, p.s, outsideCred, outside, plainRef).Step.IsNull(), true)
}
