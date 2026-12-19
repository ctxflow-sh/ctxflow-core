//go:build integration

package analytics

import (
	"slices"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// jobSpan is the span that was active when pipeline(run) opened, with the exception event the SDK puts the run on.
func jobSpan(trace, span int, run, name string) harness.OTLPSpan {
	attrs := []harness.KeyValue{harness.Attribute("exception.type", "RuntimeError"), harness.Attribute("ctxflow.pipeline.id", run)}
	if name != "" {
		attrs = append(attrs, harness.Attribute("ctxflow.pipeline.name", name))
	}
	job := harness.NewSpan(harness.SpanOptions{Name: "job crm-sync", Trace: trace, Span: span, To: 9000, Failed: true})
	job["events"] = []any{map[string]any{"name": "exception", "timeUnixNano": harness.Nano("09:00:00", 5000), "attributes": attrs}}
	return job
}

// runRow is a run of the pipeline list, runGroup a group of the list grouped by name, as these tests read them.
type (
	runRow struct {
		Ref           string `json:"ref"`
		Status        string `json:"status"`
		StepCount     int    `json:"stepCount"`
		StepNameCount int    `json:"stepNameCount"`
		FailedSteps   int    `json:"failedSteps"`
	}
	runGroup struct {
		Key        string `json:"key"`
		Runs       int    `json:"runs"`
		FailedRuns int    `json:"failedRuns"`
	}
)

// runRefs lists the refs of the runs, in order.
func runRefs(runs []runRow) []string {
	refs := make([]string, len(runs))
	for i, r := range runs {
		refs[i] = r.Ref
	}
	return refs
}

// runDetail is the part of a pipeline run that the tests read.
type runDetail struct {
	Status    string `json:"status"`
	Steps     *[]any `json:"steps"`
	RunErrors []struct {
		Type string `json:"type"`
		Span *struct {
			SpanRef string `json:"spanRef"`
		} `json:"span"`
	} `json:"runErrors"`
}

// healthFailedRuns is the failed runs figure of the environment health.
type healthFailedRuns struct {
	Data struct {
		Pipelines struct {
			FailedRuns struct {
				Value *struct {
					Numerator   int `json:"numerator"`
					Denominator int `json:"denominator"`
				} `json:"value"`
			} `json:"failedRuns"`
		} `json:"pipelines"`
	} `json:"data"`
}

type runErrorSuite struct {
	s *harness.Server
}

func TestRunErrorEvent(t *testing.T) {
	e := &runErrorSuite{s: harness.StartServer(t)}
	t.Run("the crm-sync-003 shape is failed in the list, the filter, the groups, the detail and Health", e.failedEverywhere)
	t.Run("a run whose only span is a failed job span with no step is failed, has zero steps and counts in Health", e.noStep)
	t.Run("a non-agent span marked with the conversation id does not add a turn next to the agent turn", e.markedRoot)
}

// runs reads the pipeline list of the environment with the query.
func (e *runErrorSuite) runs(t *testing.T, owner harness.Credential, api, query string) []runRow {
	t.Helper()
	return harness.GetJSON[struct{ Items []runRow }](t, e.s, owner, api+"/pipelines?"+harness.Window+query).Items
}

// assertRunError fails unless the run is failed and has exactly one run error, of type RuntimeError, on a span.
func assertRunError(t *testing.T, detail runDetail) {
	t.Helper()
	harness.Equal(t, "run status", detail.Status, "failed")
	if len(detail.RunErrors) != 1 {
		t.Fatalf("%d run errors, want 1: %+v", len(detail.RunErrors), detail.RunErrors)
	}
	runError := detail.RunErrors[0]
	harness.Equal(t, "run error type", runError.Type, "RuntimeError")
	if span := harness.Deref(t, runError.Span, "span of the run error"); span.SpanRef == "" {
		t.Error("the span of the run error has no spanRef")
	}
}

// assertFailedRuns fails unless the health of the environment counts numerator failed runs among denominator.
func (e *runErrorSuite) assertFailedRuns(t *testing.T, owner harness.Credential, api string, numerator, denominator int) {
	t.Helper()
	health := harness.GetJSON[healthFailedRuns](t, e.s, owner, api+"/health?"+harness.RecentWindow())
	got := harness.Deref(t, health.Data.Pipelines.FailedRuns.Value, "failed runs value")
	harness.Equal(t, "failed runs", [2]int{got.Numerator, got.Denominator}, [2]int{numerator, denominator})
}

func (e *runErrorSuite) failedEverywhere(t *testing.T) {
	tenant := harness.SeedTenant(t, "rt-run-error")
	owner := harness.Credential{Cookie: harness.SeedSession(t, tenant)}
	api := "/api/v1/environments/" + tenant.EnvironmentID
	send := func(spans ...harness.OTLPSpan) {
		harness.IngestOK(t, e.s, tenant.Secret, harness.RequestBody("svc", spans...))
	}
	run := func(id string) *harness.Pipeline { return &harness.Pipeline{ID: id, Name: "crm-sync"} }
	page := []harness.StepArtifact{{Kind: "page", ID: "p1"}}
	// Failed: the step is fine, the error is raised outside it, on the unmarked job span.
	send(jobSpan(1, 1, "crm-sync-003", "crm-sync"),
		harness.StepSpan(harness.StepOptions{Name: "extract", Trace: 1, Span: 2, Parent: 1, From: 100, To: 2000, Pipeline: run("crm-sync-003")}))
	// Ok control: same shape, no error.
	send(harness.NewSpan(harness.SpanOptions{Name: "job crm-sync", Trace: 2, Span: 3, To: 9000}),
		harness.StepSpan(harness.StepOptions{Name: "extract", Trace: 2, Span: 4, Parent: 3, From: 100, To: 2000, Pipeline: run("crm-sync-004")}))
	// A failed step that a retry took over: the run-level error is not taken over by a retry.
	send(jobSpan(3, 5, "crm-sync-005", "crm-sync"),
		harness.StepSpan(harness.StepOptions{
			Name: "load", Trace: 3, Span: 6, Parent: 5, Attempt: 1, Failed: true, Pipeline: run("crm-sync-005"), Inputs: page,
		}),
		harness.StepSpan(harness.StepOptions{
			Name: "load", Trace: 3, Span: 7, Parent: 5, Attempt: 2, From: 3000, To: 4000, Pipeline: run("crm-sync-005"), Inputs: page,
		}))

	statuses := map[string]string{}
	for _, r := range e.runs(t, owner, api, "&limit=50") {
		statuses[r.Ref] = r.Status
	}
	harness.Equal(t, "status of each run", statuses, map[string]string{"crm-sync-003": "failed", "crm-sync-004": "ok", "crm-sync-005": "failed"})
	harness.Equal(t, "failed runs", slices.Sorted(slices.Values(runRefs(e.runs(t, owner, api, "&status=failed")))),
		[]string{"crm-sync-003", "crm-sync-005"})
	harness.Equal(t, "ok runs", runRefs(e.runs(t, owner, api, "&status=ok")), []string{"crm-sync-004"})
	groups := harness.GetJSON[struct{ Groups []runGroup }](t, e.s, owner, api+"/pipelines?"+harness.Window+"&groupBy=name&limit=10")
	harness.Equal(t, "first group", harness.First(t, groups.Groups, "pipeline groups"), runGroup{Key: "crm-sync", Runs: 3, FailedRuns: 2})
	assertRunError(t, harness.GetJSON[runDetail](t, e.s, owner, api+"/pipelines/crm-sync-003"))
	e.assertFailedRuns(t, owner, api, 2, 3)
}

func (e *runErrorSuite) noStep(t *testing.T) {
	tenant := harness.SeedTenant(t, "rt-run-no-step")
	owner := harness.Credential{Cookie: harness.SeedSession(t, tenant)}
	api := "/api/v1/environments/" + tenant.EnvironmentID
	job := jobSpan(1, 1, "solo-001", "solo")
	job["attributes"] = []harness.KeyValue{harness.Attribute("ctxflow.pipeline.id", "solo-001"), harness.Attribute("ctxflow.pipeline.name", "solo")}
	harness.IngestOK(t, e.s, tenant.Secret, harness.RequestBody("svc", job))

	harness.Equal(t, "the runs", e.runs(t, owner, api, "&limit=50"), []runRow{{Ref: "solo-001", Status: "failed"}})
	harness.Equal(t, "failed runs", runRefs(e.runs(t, owner, api, "&status=failed")), []string{"solo-001"})
	detail := harness.GetJSON[runDetail](t, e.s, owner, api+"/pipelines/solo-001")
	assertRunError(t, detail)
	if steps := harness.Deref(t, detail.Steps, "steps of the run"); len(steps) != 0 {
		t.Errorf("steps of the run: %v, want none", steps)
	}
	e.assertFailedRuns(t, owner, api, 1, 1)
}

func (e *runErrorSuite) markedRoot(t *testing.T) {
	tenant := harness.SeedTenant(t, "rt-conv-marked-root")
	owner := harness.Credential{Cookie: harness.SeedSession(t, tenant)}
	api := "/api/v1/environments/" + tenant.EnvironmentID
	conversation := harness.Attribute("ctxflow.conversation.id", "s-marked")
	root := harness.NewSpan(harness.SpanOptions{Name: "GET /chat", Trace: 1, Span: 1, To: 5000, Kind: 2, Attributes: []harness.KeyValue{conversation}})
	agent := harness.AgentSpan("support", harness.SpanOptions{
		Trace: 1, Span: 2, Parent: 1, From: 100, To: 4000, Attributes: []harness.KeyValue{conversation},
	})
	harness.IngestOK(t, e.s, tenant.Secret, harness.RequestBody("svc", root, agent))

	conversations := harness.GetJSON[struct{ Items []conversationRow }](t, e.s, owner, api+"/conversations?"+harness.Window+"&limit=100")
	found := harness.Find(t, conversations.Items, "conversation s-marked", func(c conversationRow) bool { return c.Key == "s-marked" })
	turns := harness.GetJSON[struct{ Items []turnSummary }](t, e.s, owner, api+"/conversations/"+found.Ref+"/turns")
	harness.Equal(t, "turns of the conversation", turnRefs(turns.Items), []string{harness.TraceOf(1) + "-" + harness.SpanOf(2)})
}
