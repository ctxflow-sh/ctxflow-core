//go:build integration

package analytics

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// runsFixture is the environment of the runs test: a pdf pipeline with a retried step, two workers, a child run, a
// failed run, and a small pipeline whose chunk a turn retrieves.
type runsFixture struct {
	s      *harness.Server
	tenant harness.Tenant
	cred   harness.Credential
	list   harness.PipelineRunPage
}

// hashOf is the text hash of the chunk number i: i in hex, padded to 64 characters.
func hashOf(i int) string { return fmt.Sprintf("%064x", i) }

func chunkArtifact(id string, hash string) harness.StepArtifact {
	return harness.StepArtifact{Kind: "chunk", ID: id, Hash: hash}
}

// seedRuns posts the spans of the fixture.
func (f *runsFixture) seedRuns(t *testing.T) {
	chunks := make([]harness.StepArtifact, 50)
	for i := range chunks {
		chunks[i] = chunkArtifact(fmt.Sprintf("c-%d", i+1), hashOf(i+1))
	}
	pdf := &harness.Pipeline{ID: "pdf", Name: "pdf-ingest"}
	text := harness.StepArtifact{Kind: "text", ID: "t-1", Hash: hashOf(900)}
	page := []harness.StepArtifact{{Kind: "page", ID: "pg-1"}}
	harness.IngestSpans(t, f.s, f.tenant,
		harness.StepSpan(harness.StepOptions{Name: "ocr", Trace: 1, Span: 1, From: 0, To: 1000, Attempt: 1, Failed: true, Pipeline: pdf, Inputs: page}),
		harness.StepSpan(harness.StepOptions{
			Name: "ocr", Trace: 1, Span: 2, From: 2000, To: 3000, Attempt: 2, Pipeline: pdf, Inputs: page,
			Outputs: []harness.StepArtifact{text},
		}),
		harness.StepSpan(harness.StepOptions{
			Name: "split", Trace: 1, Span: 3, From: 3100, To: 4000, Pipeline: pdf,
			Inputs: []harness.StepArtifact{text}, Outputs: chunks,
		}),
		harness.StepSpan(harness.StepOptions{
			Name: "embed", Trace: 1, Span: 4, Parent: 3, From: 3200, To: 3900, Pipeline: pdf, Inputs: chunks[:2],
			Outputs: []harness.StepArtifact{{Kind: "vector", ID: "v-1"}, {Kind: "vector", ID: "v-2"}}, Derived: [][]int{{0}, {1}},
		}),
	)
	// The dedup step is written by another worker: the run is in two worker groups. Three chunks in, two out by pairs:
	// the third is dropped.
	harness.IngestOK(t, f.s, f.tenant.Secret, harness.RequestBody("dedup-worker",
		harness.StepSpan(harness.StepOptions{
			Name: "dedup", Trace: 1, Span: 5, From: 4100, To: 4500, Pipeline: pdf, Inputs: chunks[2:5],
			Outputs: []harness.StepArtifact{{Kind: "unique", ID: "u-3"}, {Kind: "unique", ID: "u-4"}}, Derived: [][]int{{0}, {1}},
		})))
	harness.IngestSpans(t, f.s, f.tenant, harness.StepSpan(harness.StepOptions{
		Name: "ocr-page", Trace: 2, Span: 6,
		Pipeline: &harness.Pipeline{ID: "pdf-page-7", Name: "page", Parent: "pdf"},
	}))
	harness.IngestSpans(t, f.s, f.tenant, harness.StepSpan(harness.StepOptions{
		Name: "fetch", Trace: 3, Span: 7, Failed: true,
		Pipeline: &harness.Pipeline{ID: "broken", Name: "broken"},
	}))
	// A small pipeline whose chunk a turn retrieves, written by an ingest.upsert with no pipeline (a run of a trace).
	small := make([]harness.StepArtifact, 3)
	for i, id := range []string{"m-1", "m-2", "m-3"} {
		small[i] = chunkArtifact(id, hashOf(100+i))
	}
	harness.IngestSpans(t, f.s, f.tenant, harness.StepSpan(harness.StepOptions{
		Name: "split", Trace: 4, Span: 8,
		Pipeline: &harness.Pipeline{ID: "mini", Name: "mini"}, Inputs: []harness.StepArtifact{{Kind: "text", ID: "mt-1", Hash: hashOf(901)}}, Outputs: small,
	}))
	upsert := func(trace, span int, at, id, hash string) map[string]any {
		return harness.PipelineBody(harness.PipelineSpan{
			Name: "ingest.upsert", Service: "idx-a", Trace: trace, Span: span, At: at,
			IDs: []string{id}, Hashes: []string{hash},
		})
	}
	harness.IngestOK(t, f.s, f.tenant.Secret, upsert(5, 9, "08:40:00", "m-1", hashOf(100)))
	harness.IngestOK(t, f.s, f.tenant.Secret, harness.ChunkReadBody("1", "09:00:00", []string{"m-1"}, []string{hashOf(100)}))
	// c-1 is written at v1, read, then rewritten: the read version is replaced. A turn that reads the rewritten version
	// must not hang on the version of the first write.
	harness.IngestOK(t, f.s, f.tenant.Secret, upsert(6, 10, "08:30:00", "c-1", hashOf(1)))
	harness.IngestOK(t, f.s, f.tenant.Secret, harness.ChunkReadBody("2", "09:10:00", []string{"c-1"}, []string{hashOf(1)}))
	harness.IngestOK(t, f.s, f.tenant.Secret, harness.ChunkReadBody("3", "10:30:00", []string{"c-1"}, []string{hashOf(777)}))
	harness.IngestOK(t, f.s, f.tenant.Secret, upsert(6, 11, "10:00:00", "c-1", hashOf(777)))
}

// names lists the labels of the runs of the query, sorted.
func (f *runsFixture) names(t *testing.T, query string) []string {
	t.Helper()
	return harness.RunLabels(t, f.s, f.cred, f.tenant, "limit=50&"+query)
}

// groupCounts reads the groups of the query as key -> [runs, failed runs, runs with inputs not through].
func (f *runsFixture) groupCounts(t *testing.T, cred harness.Credential, tenant harness.Tenant, query string) map[string][3]int {
	t.Helper()
	groups := harness.OK[pipelineGroups](t, harness.Get(t, f.s, cred, tenant.API()+"/pipelines?"+harness.Window+"&"+query))
	out := map[string][3]int{}
	for _, g := range groups.Groups {
		out[g.Key] = [3]int{g.Runs, g.FailedRuns, g.NotThroughRuns}
	}
	return out
}

// groupRow is a group of the run list.
type groupRow struct {
	Key            string `json:"key"`
	Runs           int    `json:"runs"`
	FailedRuns     int    `json:"failedRuns"`
	NotThroughRuns int    `json:"notThroughRuns"`
}

type pipelineGroups struct {
	Groups []groupRow `json:"groups"`
}

type pipelineFacets struct {
	ArtifactKinds []string `json:"artifactKinds"`
	Names         []string `json:"names"`
	Steps         []string `json:"steps"`
	Truncated     bool     `json:"truncated"`
	Workers       []string `json:"workers"`
}

func (f *runsFixture) facets(t *testing.T, cred harness.Credential, tenant harness.Tenant) pipelineFacets {
	t.Helper()
	return harness.OK[pipelineFacets](t, harness.Get(t, f.s, cred, tenant.API()+"/pipelines/facets"))
}

// assertContainsAll fails unless got holds every wanted item.
func assertContainsAll(t testing.TB, what string, got []string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !slices.Contains(got, w) {
			t.Errorf("%s: %v does not hold %q", what, got, w)
		}
	}
}

func (p *provenanceSuite) runs(t *testing.T) {
	tenant := harness.SeedTenant(t, "pv-uc16")
	f := &runsFixture{s: p.s, tenant: tenant, cred: harness.OwnerCredential(t, tenant)}
	f.seedRuns(t)
	f.list = harness.PipelineRuns(t, f.s, f.cred, tenant, "limit=50")
	pdf := f.checkRunList(t)
	f.checkFilters(t)
	f.checkGroups(t)
	f.checkOtherEnvironments(t, pdf)
	f.checkPaging(t)
	f.checkDetail(t, pdf)
	f.checkForwardGraph(t, pdf)
	f.checkVersions(t)
	f.checkHealth(t)
	f.checkNotInstrumented(t, pdf)
}

// checkRunList checks the runs of the list and returns the pdf run.
func (f *runsFixture) checkRunList(t *testing.T) harness.PipelineRun {
	harness.Equal(t, "instrumented", f.list.Instrumented, true)
	labels := harness.Pluck(f.list.Items, harness.PipelineRun.Label)
	slices.Sort(labels)
	harness.Equal(t, "runs", labels, []string{"broken", "mini", "page", "pdf-ingest"})
	// The retried ocr does not fail the run; a failed step nobody retried does. An ingest.upsert with no pipeline id is no run.
	pdf := harness.RunNamed(t, f.list.Items, "pdf-ingest")
	harness.Equal(t, "pdf-ingest", [5]any{pdf.Status, pdf.StepCount, pdf.FailedSteps, pdf.TraceCount, pdf.ParentRef}, [5]any{"ok", 5, 0, 1, (*string)(nil)})
	broken := harness.RunNamed(t, f.list.Items, "broken")
	harness.Equal(t, "broken", [2]any{broken.Status, broken.FailedSteps}, [2]any{"failed", 1})
	child := harness.RunNamed(t, f.list.Items, "page")
	harness.Equal(t, "parent of page", harness.Deref(t, child.ParentRef, "parentRef"), pdf.Ref)
	harness.Equal(t, "parent name of page", harness.Deref(t, child.ParentName, "parentName"), "pdf-ingest")
	failed := harness.PipelineRuns(t, f.s, f.cred, f.tenant, "status=failed")
	var failedNames []string
	for _, r := range failed.Items {
		failedNames = append(failedNames, harness.Deref(t, r.Name, "name"))
	}
	harness.Equal(t, "failed runs", failedNames, []string{"broken"})
	return pdf
}

// checkFilters checks the search, the filters and the bad queries over the same dataset.
func (f *runsFixture) checkFilters(t *testing.T) {
	harness.Equal(t, "runs in the list", len(f.list.Items), 4)
	miniRef := harness.RunLabeled(t, f.list.Items, "mini").Ref
	// Text on the pipeline name (any case) and the run ref; % is a plain character. The run ref is the raw pipeline id
	// (pdf-page-7), so it matches too.
	for _, c := range []struct {
		query string
		want  []string
	}{
		{"q=pdf", []string{"page", "pdf-ingest"}},
		{"q=PDF-ING", []string{"pdf-ingest"}},
		{"q=" + miniRef[:min(len(miniRef), 10)], []string{"mini"}},
		{"q=%25", nil},
		{"q=nothing-like-it", nil},
		// Exact pipeline name, worker of any step (a run of a trace too), step name, artifact as input or output.
		{"name=pdf-ingest", []string{"pdf-ingest"}},
		{"name=pdf", nil},
		{"worker=dedup-worker", []string{"pdf-ingest"}},
		{"worker=svc", []string{"broken", "mini", "page", "pdf-ingest"}},
		// The ingest.upsert spans have no pipeline id: they are in no run.
		{"worker=idx-a", nil},
		{"step=ocr", []string{"pdf-ingest"}},
		{"step=ocr-page", []string{"page"}},
		{"step=oc", nil},
		{"artifactKind=page&artifactRef=pg-1", []string{"pdf-ingest"}},
		{"artifactKind=chunk&artifactRef=m-1", []string{"mini"}},
		{"artifactKind=document&artifactRef=m-1", nil},
		// Combined with each other, with status and with paging.
		{"worker=svc&status=failed", []string{"broken"}},
		{"q=pdf&step=dedup&worker=dedup-worker", []string{"pdf-ingest"}},
		{"worker=svc&step=ingest.upsert", nil},
		{"worker=idx-a&artifactKind=chunk&artifactRef=m-1", nil},
	} {
		harness.Equal(t, c.query, f.names(t, c.query), cmpNil(c.want))
	}
	first := harness.PipelineRuns(t, f.s, f.cred, f.tenant, "worker=svc&limit=3")
	second := harness.PipelineRuns(t, f.s, f.cred, f.tenant, "worker=svc&limit=3&cursor="+harness.Deref(t, first.NextCursor, "nextCursor"))
	harness.Equal(t, "first page", len(first.Items), 3)
	harness.Equal(t, "second page", len(second.Items), 1)
	harness.Equal(t, "cursor of the last page", second.NextCursor, (*string)(nil))
	for _, bad := range []string{"artifactKind=chunk", "artifactRef=c-1", "group=x", "q=", "groupBy=status&group=bogus", "groupBy=day&group=2027-02-30", "groupBy=colour"} {
		harness.Equal(t, bad, harness.Get(t, f.s, f.cred, f.tenant.API()+"/pipelines?"+harness.Window+"&"+bad).Status, 400)
	}
	// The pickers come from the data.
	facets := f.facets(t, f.cred, f.tenant)
	harness.Equal(t, "names", facets.Names, []string{"broken", "mini", "page", "pdf-ingest"})
	// idx-a only wrote spans with no pipeline id: it is the worker of no run.
	harness.Equal(t, "workers", facets.Workers, []string{"dedup-worker", "svc"})
	assertContainsAll(t, "steps", facets.Steps, "dedup", "ocr", "ocr-page", "split")
	assertContainsAll(t, "artifact kinds", facets.ArtifactKinds, "chunk", "page", "text", "unique", "vector")
	harness.Equal(t, "truncated", facets.Truncated, false)
}

// cmpNil is the list, or an empty one for nil, so that a want of "nothing" equals a got of "nothing".
func cmpNil(want []string) []string {
	if want == nil {
		return []string{}
	}
	return want
}

// checkGroups checks the counts of runs, failed runs and runs with inputs not through, by group.
func (f *runsFixture) checkGroups(t *testing.T) {
	groups := func(query string) map[string][3]int { return f.groupCounts(t, f.cred, f.tenant, query) }
	// No run without a pipeline id: the two ingest.upsert traces are in no group.
	harness.Equal(t, "by name", groups("groupBy=name"), map[string][3]int{"broken": {1, 1, 0}, "mini": {1, 0, 0}, "page": {1, 0, 0}, "pdf-ingest": {1, 0, 0}})
	// The pdf run has a step of each of two workers: it is in both groups.
	harness.Equal(t, "by worker", groups("groupBy=worker"), map[string][3]int{"svc": {4, 1, 0}, "dedup-worker": {1, 0, 0}})
	harness.Equal(t, "worker dedup-worker", f.names(t, "groupBy=worker&group=dedup-worker"), []string{"pdf-ingest"})
	assertContainsAll(t, "worker svc", f.names(t, "groupBy=worker&group=svc"), "pdf-ingest")
	harness.Equal(t, "by status", groups("groupBy=status"), map[string][3]int{"failed": {1, 1, 0}, "ok": {3, 0, 0}})
	harness.Equal(t, "status failed", f.names(t, "groupBy=status&group=failed"), []string{"broken"})
	harness.Equal(t, "status ok", len(f.names(t, "groupBy=status&group=ok")), 3)
	harness.Equal(t, "status notThrough", f.names(t, "groupBy=status&group=notThrough"), []string{})
	harness.Equal(t, "by day", groups("groupBy=day"), map[string][3]int{harness.ScenarioDay: {4, 1, 0}})
	harness.Equal(t, "day "+harness.ScenarioDay, len(f.names(t, "groupBy=day&group="+harness.ScenarioDay)), 4)
	harness.Equal(t, "day "+harness.Day(1), f.names(t, "groupBy=day&group="+harness.Day(1)), []string{})
	// q=pdf also matches the run ref pdf-page-7 of the child run.
	harness.Equal(t, "worker with q=pdf", groups("groupBy=worker&q=pdf"), map[string][3]int{"svc": {2, 0, 0}, "dedup-worker": {1, 0, 0}})
	paged := harness.PipelineRuns(t, f.s, f.cred, f.tenant, "groupBy=day&group="+harness.ScenarioDay+"&limit=2")
	harness.Equal(t, "group page", len(paged.Items), 2)
	if paged.NextCursor == nil {
		t.Error("the group page has no next cursor")
	}
}

// checkPaging checks that two pages of two give the same rows as one (keyset paging).
func (f *runsFixture) checkPaging(t *testing.T) {
	first := harness.PipelineRuns(t, f.s, f.cred, f.tenant, "limit=2")
	second := harness.PipelineRuns(t, f.s, f.cred, f.tenant, "limit=2&cursor="+harness.Deref(t, first.NextCursor, "nextCursor"))
	var got, want []string
	for _, r := range append(slices.Clone(first.Items), second.Items...) {
		got = append(got, r.Ref)
	}
	if len(f.list.Items) < 4 {
		t.Fatalf("the list has %d runs, want at least 4", len(f.list.Items))
	}
	for _, r := range f.list.Items[:4] {
		want = append(want, r.Ref)
	}
	harness.Equal(t, "refs of two pages of two", got, want)
}

// checkOtherEnvironments checks that the runs and values of another tenant, and of another environment of the same
// tenant, with the same names never cross.
func (f *runsFixture) checkOtherEnvironments(t *testing.T, pdf harness.PipelineRun) {
	other := harness.SeedTenant(t, "pv-uc16-other")
	otherCred := harness.OwnerCredential(t, other)
	chunk := []harness.StepArtifact{chunkArtifact("m-1", harness.HexHash("1"))}
	pl := &harness.Pipeline{ID: "pdf", Name: "pdf-ingest"}
	harness.IngestSpans(t, f.s, other, harness.StepSpan(harness.StepOptions{Name: "ocr", Trace: 1, Span: 1, Pipeline: pl, Outputs: chunk}))
	for _, query := range []string{"q=pdf", "name=pdf-ingest", "worker=svc", "step=ocr", "artifactKind=chunk&artifactRef=m-1"} {
		theirs := harness.PipelineRuns(t, f.s, otherCred, other, query)
		harness.Equal(t, query+": runs", len(theirs.Items), 1)
		// The run ref is the raw pipeline id, so both environments have a run pdf: this one is its own run of one step,
		// not the five steps of the first environment.
		one := harness.First(t, theirs.Items, query+": runs")
		harness.Equal(t, query+": run", [2]any{one.Ref, one.StepCount}, [2]any{pdf.Ref, 1})
	}
	harness.Equal(t, "other by worker", f.groupCounts(t, otherCred, other, "groupBy=worker"), map[string][3]int{"svc": {1, 0, 0}})
	facets := f.facets(t, otherCred, other)
	harness.Equal(t, "other facets", [3][]string{facets.Names, facets.Workers, facets.Steps}, [3][]string{{"pdf-ingest"}, {"svc"}, {"ocr"}})
	if status := harness.Get(t, f.s, otherCred, f.tenant.API()+"/pipelines/facets").Status; status == 200 {
		t.Errorf("facets of another tenant -> %d", status)
	}

	// Another environment of the SAME tenant with the same names, worker and chunk, and names of its own: the chain key
	// keeps it out of every search, filter, group and picker of this one.
	envB := harness.SeedEnvironment(t, f.tenant, "pv-uc22-env-b")
	harness.IngestOK(t, f.s, envB.Secret, harness.RequestBody("svc",
		harness.StepSpan(harness.StepOptions{Name: "ocr", Trace: 1, Span: 1, Pipeline: pl, Outputs: chunk}),
		harness.StepSpan(harness.StepOptions{Name: "b-only-step", Trace: 1, Span: 2, Pipeline: pl, Inputs: chunk})))
	harness.IngestOK(t, f.s, envB.Secret, harness.RequestBody("b-worker",
		harness.StepSpan(harness.StepOptions{Name: "b-only-run", Trace: 2, Span: 1, Pipeline: &harness.Pipeline{ID: "b-only", Name: "b-only"}})))
	for _, c := range []struct {
		query string
		want  []string
	}{
		{"q=pdf", []string{"page", "pdf-ingest"}},
		{"q=b-only", nil},
		{"worker=b-worker", nil},
		{"step=b-only-step", nil},
		{"name=b-only", nil},
		{"artifactKind=chunk&artifactRef=m-1", []string{"mini"}},
	} {
		harness.Equal(t, c.query, f.names(t, c.query), cmpNil(c.want))
	}
	harness.Equal(t, "worker=svc", len(f.names(t, "worker=svc")), 4)
	harness.Equal(t, "by worker", f.groupCounts(t, f.cred, f.tenant, "groupBy=worker"), map[string][3]int{"svc": {4, 1, 0}, "dedup-worker": {1, 0, 0}})
	if _, found := f.groupCounts(t, f.cred, f.tenant, "groupBy=name")["b-only"]; found {
		t.Error("the group b-only of the other environment is in the groups by name")
	}
	harness.Equal(t, "by status", f.groupCounts(t, f.cred, f.tenant, "groupBy=status"), map[string][3]int{"failed": {1, 1, 0}, "ok": {3, 0, 0}})
	mine := f.facets(t, f.cred, f.tenant)
	harness.Equal(t, "names", mine.Names, []string{"broken", "mini", "page", "pdf-ingest"})
	// idx-a only wrote spans with no pipeline id: it is the worker of no run.
	harness.Equal(t, "workers", mine.Workers, []string{"dedup-worker", "svc"})
	for _, step := range []string{"b-only-step", "b-only-run"} {
		if slices.Contains(mine.Steps, step) {
			t.Errorf("steps hold %s of the other environment", step)
		}
	}
	// And the other way: B sees only its own rows (read with the session of the tenant, which owns both).
	namesB := func(query string) []string { return harness.RunLabels(t, f.s, f.cred, envB, "limit=50&"+query) }
	harness.Equal(t, "B worker=svc", namesB("worker=svc"), []string{"pdf-ingest"})
	harness.Equal(t, "B worker=idx-a", namesB("worker=idx-a"), []string{})
	harness.Equal(t, "B name=broken", namesB("name=broken"), []string{})
	harness.Equal(t, "B workers", f.facets(t, f.cred, envB).Workers, []string{"b-worker", "svc"})
}

// checkNotInstrumented checks that an environment with no step is not instrumented, in the list and in Health.
func (f *runsFixture) checkNotInstrumented(t *testing.T, pdf harness.PipelineRun) {
	plain := harness.SeedTenant(t, "pv-uc16-plain")
	cred := harness.OwnerCredential(t, plain)
	harness.IngestOK(t, f.s, plain.Secret, harness.ChunkReadBody("1", "09:00:00", []string{"x-1"}, []string{hashOf(5)}))
	none := harness.PipelineRuns(t, f.s, cred, plain, "")
	harness.Equal(t, "runs", len(none.Items), 0)
	harness.Equal(t, "instrumented", none.Instrumented, false)
	// The same environment in Health: spans arrive, but pipelines and artifacts are unavailable, never 0.
	h := healthOf(t, f.s, cred, plain)
	harness.Equal(t, "received", h.Data.Ingest.Received.Status, "available")
	if h.Data.Ingest.LastReceived.Ingestion != nil {
		t.Errorf("last ingestion: %s, want none", *h.Data.Ingest.LastReceived.Ingestion)
	}
	data := h.Data
	for name, fig := range map[string]figure{
		"runs": data.Pipelines.Runs, "failedRuns": data.Pipelines.FailedRuns, "notThrough": data.Pipelines.NotThrough,
		"duration": data.Pipelines.Duration, "lastRuns": data.Pipelines.LastRuns, "created": data.Artifacts.Created,
		"documentsUpdated": data.Artifacts.DocumentsUpdated, "chunks": data.Artifacts.Chunks,
	} {
		if fig.Status != "unavailable" || !fig.isNull() || fig.Reason == "" {
			t.Errorf("figure %s: %+v, want unavailable, no value and a reason", name, fig)
		}
	}
	harness.Equal(t, "rejections", strings.TrimSpace(string(data.Ingest.Rejections.Value)), "[]")
	// A run of another environment is a 404.
	harness.Equal(t, "run of another environment", harness.Get(t, f.s, cred, plain.API()+"/pipelines/"+pdf.Ref).Status, 404)
}
