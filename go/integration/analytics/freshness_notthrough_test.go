//go:build integration

package analytics

import (
	"fmt"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// parseBody is an ingest.parse of doc-1 at the version, in the trace 1 (the span labels the write).
func parseBody(span int, at, version string) map[string]any {
	return harness.PipelineBody(harness.PipelineSpan{
		Name: "ingest.parse", Service: "parser", Trace: 1, Span: span, At: at,
		SourceID: "doc-1", SourceVersion: version, SourceHash: harness.HexHash("a"),
	})
}

func (f *freshnessSuite) twoHopChain(t *testing.T) {
	h1 := harness.HexHash("1")
	run := func(label string, parseAgain bool) pdfEnv {
		tenant := harness.SeedTenant(t, label)
		harness.IngestOK(t, f.s, tenant.Secret, parseBody(1, "08:00:00", "v1"))
		for _, p := range []harness.PipelineSpan{
			{Name: "ingest.chunk", Service: "splitter", Trace: 1, Span: 2, At: "08:01:00"},
			{Name: "ingest.upsert", Service: "idx-a", Trace: 2, Span: 3, At: "08:02:00"},
		} {
			p.SourceID, p.SourceVersion, p.IDs, p.Hashes = "doc-1", "v1", []string{"c-1"}, []string{h1}
			harness.IngestOK(t, f.s, tenant.Secret, harness.PipelineBody(p))
		}
		if parseAgain {
			harness.IngestOK(t, f.s, tenant.Secret, parseBody(4, "08:30:00", "v2"))
		}
		harness.IngestOK(t, f.s, tenant.Secret, harness.ChunkReadBody("1", "09:00:00", []string{"c-1"}, []string{h1}))
		return pdfEnv{tenant: tenant, cred: harness.OwnerCredential(t, tenant)}
	}
	stale := run("pv-uc20-v2", true)
	g := f.chainOf(t, stale, "1", "")
	harness.Equal(t, "stale context", f.lineageOf(t, stale).sourceVerdict(), [2]string{"stale", "version_mismatch"})
	c := assertChain(t, "newer document", g, "stale", "newer_version")
	harness.Equal(t, "stale nodes", c.StaleNodeIDs, []string{g.artifactNamed(t, "doc-1").ID})
	fresh := run("pv-uc20-v1", false)
	harness.Equal(t, "current context", f.lineageOf(t, fresh).sourceVerdict(), [2]string{"current", "version_match"})
	assertChain(t, "same document", f.chainOf(t, fresh, "1", ""), "current", "judged_current")
	// No step in the environment: not instrumented, no chain.
	empty := harness.SeedTenant(t, "pv-uc20-empty")
	harness.IngestOK(t, f.s, empty.Secret, harness.ChunkReadBody("1", "09:00:00", []string{"c-1"}, []string{h1}))
	none := f.chainOf(t, pdfEnv{tenant: empty, cred: harness.OwnerCredential(t, empty)}, "1", "")
	harness.Equal(t, "instrumented", none.Instrumented, false)
	if none.Chain != nil {
		t.Errorf("an environment with no steps has a chain: %+v", none.Chain)
	}
}

// sourceVerdict is the stale context of the item: its state and its reason.
func (v verdict) sourceVerdict() [2]string { return [2]string{v.SourceState, v.SourceReasonCode} }

// pdf2 is extract d-2 -> p-1..p-3, ocr of each page in its own trace (p-3 fails), merge t-1 t-2 -> m-1, split -> c-5,
// upsert, read c-5; more are spans of the same request.
func (f *freshnessSuite) pdf2(t *testing.T, label string, more ...harness.OTLPSpan) pdfEnv {
	t.Helper()
	tenant := harness.SeedTenant(t, label)
	pl := &harness.Pipeline{ID: "pdf2", Name: "pdf2"}
	pageOf := func(n int) harness.StepArtifact {
		return harness.StepArtifact{Kind: "page", ID: fmt.Sprintf("p-%d", n), Hash: fmt.Sprintf("P%d", n)}
	}
	text := func(n int) harness.StepArtifact {
		return harness.StepArtifact{Kind: "text", ID: fmt.Sprintf("t-%d", n), Hash: fmt.Sprintf("T%d", n)}
	}
	merged := harness.StepArtifact{Kind: "doc", ID: "m-1", Hash: "M1"}
	h5 := harness.HexHash("5")
	one := func(a harness.StepArtifact) []harness.StepArtifact { return []harness.StepArtifact{a} }
	spans := []harness.OTLPSpan{
		harness.StepSpan(harness.StepOptions{
			Name: "extract", Trace: 11, Span: 1, At: "08:00:00", Pipeline: pl,
			Inputs: one(harness.StepArtifact{Kind: "document", ID: "d-2", Hash: "D2"}), Outputs: []harness.StepArtifact{pageOf(1), pageOf(2), pageOf(3)},
		}),
		harness.StepSpan(harness.StepOptions{Name: "ocr", Trace: 12, Span: 2, At: "08:01:00", Pipeline: pl, Inputs: one(pageOf(1)), Outputs: one(text(1))}),
		harness.StepSpan(harness.StepOptions{Name: "ocr", Trace: 13, Span: 3, At: "08:01:10", Pipeline: pl, Inputs: one(pageOf(2)), Outputs: one(text(2))}),
		harness.StepSpan(harness.StepOptions{Name: "ocr", Trace: 14, Span: 4, At: "08:01:20", Pipeline: pl, Inputs: one(pageOf(3)), Failed: true}),
		harness.StepSpan(harness.StepOptions{
			Name: "merge", Trace: 15, Span: 5, At: "08:02:00", Pipeline: pl,
			Inputs: []harness.StepArtifact{text(1), text(2)}, Outputs: one(merged),
		}),
		harness.StepSpan(harness.StepOptions{
			Name: "split", Trace: 15, Span: 6, At: "08:02:10", Pipeline: pl, Inputs: one(merged),
			Outputs: one(harness.StepArtifact{Kind: "chunk", ID: "c-5", Hash: h5}),
		}),
	}
	harness.IngestOK(t, f.s, tenant.Secret, harness.RequestBody("svc", append(spans, more...)...))
	harness.IngestOK(t, f.s, tenant.Secret, harness.PipelineBody(harness.PipelineSpan{
		Name: "ingest.upsert", Service: "idx", Trace: 16, Span: 7,
		At: "08:03:00", IDs: []string{"c-5"}, Hashes: []string{h5},
	}))
	harness.IngestOK(t, f.s, tenant.Secret, harness.ChunkReadBody("1", "09:00:00", []string{"c-5"}, []string{h5}))
	return pdfEnv{tenant: tenant, cred: harness.OwnerCredential(t, tenant)}
}

// pdf2Run is the run pdf2 of the environment as the list gives it.
func (f *freshnessSuite) pdf2Run(t *testing.T, env pdfEnv) harness.PipelineRun {
	t.Helper()
	return harness.RunNamed(t, harness.PipelineRuns(t, f.s, env.cred, env.tenant, "").Items, "pdf2")
}

// pageNotThrough is the input page ref, version label null, version key "h:"+hash, as a step lists it.
func pageNotThrough(ref, hash string) harness.NotThroughInput {
	return harness.NotThroughInput{Kind: "page", Ref: ref, VersionKey: "h:" + hash}
}

func (f *freshnessSuite) notThrough(t *testing.T) {
	f.checkOpenFailure(t)
	f.checkRetries(t)
	f.checkLooseUpserts(t)
}

// checkOpenFailure checks a failed ocr with no retry: p-3 is not through in the list, the groups, Health, the run and
// as a gap of the chain.
func (f *freshnessSuite) checkOpenFailure(t *testing.T) {
	open := f.pdf2(t, "pv-uc21-open")
	run := f.pdf2Run(t, open)
	harness.Equal(t, "run", [2]any{run.Status, run.NotThrough}, [2]any{"failed", 1})
	// The group of runs with inputs not through holds the run.
	harness.Equal(t, "runs not through", harness.RunLabels(t, f.s, open.cred, open.tenant, "groupBy=status&group=notThrough"), []string{"pdf2"})
	groups := harness.OK[pipelineGroups](t, harness.Get(t, f.s, open.cred, open.tenant.API()+"/pipelines?"+harness.Window+"&groupBy=status"))
	group := harness.Find(t, groups.Groups, "group notThrough", func(g groupRow) bool { return g.Key == "notThrough" })
	harness.Equal(t, "group notThrough", [3]int{group.Runs, group.FailedRuns, group.NotThroughRuns}, [3]int{1, 1, 1})
	// Health counts the input once, as the list does.
	notThrough := healthOf(t, f.s, open.cred, open.tenant).Data.Pipelines.NotThrough
	harness.Equal(t, "health not through", [2]string{notThrough.Status, string(notThrough.Value)}, [2]string{"available", "1"})
	detail := harness.RunDetailOf(t, f.s, open.cred, open.tenant, run.Ref)
	harness.Equal(t, "detail not through", detail.NotThrough, 1)
	failed := harness.Find(t, detail.Steps, "failed step", func(s harness.RunStep) bool { return s.Status == "failed" })
	harness.Equal(t, "failed step", [2]any{failed.NotThroughCount, failed.NotThrough}, [2]any{1, []harness.NotThroughInput{pageNotThrough("p-3", "P3")}})
	for _, st := range detail.Steps {
		if st.SpanID != failed.SpanID && (st.NotThroughCount != 0 || len(st.NotThrough) != 0) {
			t.Errorf("step %s has inputs not through: %+v", st.Name, st.NotThrough)
		}
	}
	// The chain of c-5 does not pass through ocr(p-3), but the run does: a gap that names it.
	g := f.chainOf(t, open, "1", "")
	for _, n := range g.nodesOf("step") {
		if n.Status == "failed" {
			t.Errorf("the chain has the failed step %s", n.ID)
		}
	}
	harness.Equal(t, "gaps", harness.Deref(t, g.Chain, "chain").Gaps,
		[]chainGap{{StepID: "step:" + stepIDOf(t, open.tenant, failed.SpanID), Name: "ocr", NotThrough: 1}})
}

// stepNotThrough is a step of a run with the inputs that did not get through it.
type stepNotThrough struct {
	Name       string
	NotThrough []harness.NotThroughInput
}

// checkRetries checks that a retry takes the input over, a partial retry does not, and a pair row passes an input on.
func (f *freshnessSuite) checkRetries(t *testing.T) {
	pl := &harness.Pipeline{ID: "pdf2", Name: "pdf2"}
	// A retry that ends ok takes p-3 over: nothing is left.
	retried := f.pdf2(t, "pv-uc21-retry", harness.StepSpan(harness.StepOptions{
		Name: "ocr", Trace: 17, Span: 8, At: "08:05:00", Pipeline: pl,
		Inputs:  []harness.StepArtifact{{Kind: "page", ID: "p-3", Hash: "P3"}},
		Outputs: []harness.StepArtifact{{Kind: "text", ID: "t-3", Hash: "T3"}},
	}))
	rr := f.pdf2Run(t, retried)
	harness.Equal(t, "retried run", [2]any{rr.Status, rr.NotThrough}, [2]any{"ok", 0})
	harness.Equal(t, "gaps of the retried run", harness.Deref(t, f.chainOf(t, retried, "1", "").Chain, "chain").Gaps, []chainGap{})

	// A failed ocr that took p-1 p-2 p-3 and a later ok one that took p-1 p-2: p-3 is still not through. The first
	// failed ocr of p-3 is retried, so only the batch is left.
	pages := []harness.StepArtifact{{Kind: "page", ID: "p-1", Hash: "P1"}, {Kind: "page", ID: "p-2", Hash: "P2"}, {Kind: "page", ID: "p-3", Hash: "P3"}}
	text := func(id, hash string) []harness.StepArtifact {
		return []harness.StepArtifact{{Kind: "text", ID: id, Hash: hash}}
	}
	partial := f.pdf2(t, "pv-uc21-partial",
		harness.StepSpan(harness.StepOptions{Name: "ocr-batch", Trace: 18, Span: 9, At: "08:06:00", Pipeline: pl, Inputs: pages, Failed: true}),
		harness.StepSpan(harness.StepOptions{Name: "ocr-batch", Trace: 19, Span: 10, At: "08:07:00", Pipeline: pl, Inputs: pages[:2], Outputs: text("t-9", "T9")}),
		harness.StepSpan(harness.StepOptions{Name: "ocr", Trace: 20, Span: 11, At: "08:05:00", Pipeline: pl, Inputs: pages[2:], Outputs: text("t-3", "T3")}))
	pr := f.pdf2Run(t, partial)
	harness.Equal(t, "partial run", [2]any{pr.Status, pr.NotThrough}, [2]any{"failed", 1})
	var withInputs []stepNotThrough
	for _, st := range harness.RunDetailOf(t, f.s, partial.cred, partial.tenant, pr.Ref).Steps {
		if st.NotThroughCount > 0 {
			withInputs = append(withInputs, stepNotThrough{Name: st.Name, NotThrough: st.NotThrough})
		}
	}
	harness.Equal(t, "steps with inputs not through", withInputs,
		[]stepNotThrough{{Name: "ocr-batch", NotThrough: []harness.NotThroughInput{pageNotThrough("p-3", "P3")}}})

	// A failed step with pair rows that passed p-1 on to t-8: only p-2 is not through.
	paired := f.pdf2(t, "pv-uc21-pairs", harness.StepSpan(harness.StepOptions{
		Name: "ocr-pair", Trace: 21, Span: 12, At: "08:08:00", Pipeline: pl,
		Inputs: pages[:2], Outputs: text("t-8", "T8"), Derived: [][]int{{0}}, Failed: true,
	}))
	pairedRun := f.pdf2Run(t, paired)
	harness.Equal(t, "paired run", [2]any{pairedRun.Status, pairedRun.NotThrough}, [2]any{"failed", 2})
	pairStep := harness.Find(t, harness.RunDetailOf(t, f.s, paired.cred, paired.tenant, pairedRun.Ref).Steps, "step ocr-pair", func(s harness.RunStep) bool { return s.Name == "ocr-pair" })
	harness.Equal(t, "not through of ocr-pair", pairStep.NotThrough, []harness.NotThroughInput{pageNotThrough("p-2", "P2")})
}

// checkLooseUpserts checks an upsert that failed with no pipeline and was done again in another trace: no omission; with
// no retry: one. Two upserts of one trace, no pipeline: c-8 is read, c-9 failed and was not done again. The gap joins by trace.
func (f *freshnessSuite) checkLooseUpserts(t *testing.T) {
	loose := harness.SeedTenant(t, "pv-uc21-loose")
	cred := harness.OwnerCredential(t, loose)
	upsert := func(trace, span int, at, id string, failed bool) {
		harness.IngestOK(t, f.s, loose.Secret, harness.PipelineBody(harness.PipelineSpan{
			Name: "ingest.upsert", Service: "idx", Trace: trace, Span: span,
			At: at, IDs: []string{id}, Hashes: []string{harness.HexHash(id[2:])}, Failed: failed,
		}))
	}
	upsert(31, 31, "08:00:00", "c-6", true)
	upsert(32, 32, "08:10:00", "c-6", false)
	upsert(33, 33, "08:20:00", "c-7", true)
	upsert(34, 34, "08:30:00", "c-8", false)
	upsert(34, 35, "08:30:05", "c-9", true)
	harness.IngestOK(t, f.s, loose.Secret, harness.ChunkReadBody("2", "09:00:00", []string{"c-8"}, []string{harness.HexHash("8")}))
	g := f.chainOf(t, pdfEnv{tenant: loose, cred: cred}, "2", "")
	gap := harness.Only(t, harness.Deref(t, g.Chain, "chain").Gaps, "gaps")
	harness.Equal(t, "gap", [2]any{gap.StepID, gap.NotThrough}, [2]any{"step:" + stepIDOf(t, loose, harness.SpanOf(35)), 1})
	// A trace with no pipeline id is no run: the gap above is the only place its failed span shows.
	harness.Equal(t, "runs", len(harness.PipelineRuns(t, f.s, cred, loose, "").Items), 0)
}
