//go:build integration

package analytics

import (
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// freshnessSuite tests the freshness of the chain of a retrieved item at the read, and the inputs that did not get through.
type freshnessSuite struct {
	s *harness.Server
}

func TestFreshness(t *testing.T) {
	t.Parallel()
	f := &freshnessSuite{s: harness.StartServer(t)}
	t.Run("stale when a newer version of a link was written before the read, current when after; same ms, deleted, plain value, not comparable, cut, ambiguous and no item", f.newerVersion)
	t.Run("the two-hop chain agrees with stale context, and an environment with no steps has no chain", f.twoHopChain)
	t.Run("a failed ocr with no retry leaves p-3 not through, in the list, the run and a gap of the chain; a retry or a partial retry changes it", f.notThrough)
}

// pdfEnv is a tenant with a session on it.
type pdfEnv struct {
	tenant harness.Tenant
	cred   harness.Credential
}

var (
	pdfPipeline = &harness.Pipeline{ID: "pdf", Name: "pdf"}
	pdfDoc      = harness.StepArtifact{Kind: "document", ID: "d-1", Hash: "D1"}
	pdfText     = harness.StepArtifact{Kind: "text", ID: "t-1", Hash: "T1"}
)

// pdfSteps are fetch -> d-1, extract -> p-1, ocr -> t-1@T1, split -> c-1@H1 (all before 08:01), written to the index
// at 08:00:08. With plain, the page is a plain value with no kind or hash.
func pdfSteps(plain bool) []harness.OTLPSpan {
	pageOut := harness.StepArtifact{Kind: "page", ID: "p-1", Hash: "P1"}
	if plain {
		pageOut = harness.StepArtifact{ID: "p-1"}
	}
	chunk := harness.StepArtifact{Kind: "chunk", ID: "c-1", Hash: harness.HexHash("1")}
	step := func(name string, span int, at string, in, out harness.StepArtifact) harness.OTLPSpan {
		o := harness.StepOptions{Name: name, Trace: 1, Span: span, At: at, Pipeline: pdfPipeline}
		if in.ID != "" {
			o.Inputs = []harness.StepArtifact{in}
		}
		o.Outputs = []harness.StepArtifact{out}
		return harness.StepSpan(o)
	}
	return []harness.OTLPSpan{
		step("fetch", 1, "08:00:00", harness.StepArtifact{}, pdfDoc),
		step("extract", 2, "08:00:02", pdfDoc, pageOut),
		step("ocr", 3, "08:00:04", pageOut, pdfText),
		step("split", 4, "08:00:06", pdfText, chunk),
	}
}

// upsertBody is an ingest.upsert of a chunk at 08:00:08 in the trace 2.
func upsertBody(id, hash, service string, span int) map[string]any {
	return harness.PipelineBody(harness.PipelineSpan{
		Name: "ingest.upsert", Service: service, Trace: 2, Span: span, At: "08:00:08",
		IDs: []string{id}, Hashes: []string{hash},
	})
}

// ocrAgain is another ocr of the same page that writes t-1@hash and ends at at plus to ms; n tells the runs apart.
func ocrAgain(at string, hash string, n int) harness.OTLPSpan {
	return harness.StepSpan(harness.StepOptions{
		Name: "ocr", Trace: 3 + n, Span: 6 + n, At: at, Pipeline: pdfPipeline,
		Inputs:  []harness.StepArtifact{{Kind: "page", ID: "p-1", Hash: "P1"}},
		Outputs: []harness.StepArtifact{{Kind: "text", ID: "t-1", Hash: hash}},
	})
}

// scenario is a tenant with the pdf pipeline, the index write and one read of c-1 at 09:00:00; more is posted before
// the read.
func (f *freshnessSuite) scenario(t *testing.T, label string, plain bool, more ...any) pdfEnv {
	t.Helper()
	tenant := harness.SeedTenant(t, label)
	harness.IngestOK(t, f.s, tenant.Secret, harness.RequestBody("svc", pdfSteps(plain)...))
	harness.IngestOK(t, f.s, tenant.Secret, upsertBody("c-1", harness.HexHash("1"), "idx", 5))
	for _, body := range more {
		harness.IngestOK(t, f.s, tenant.Secret, body)
	}
	harness.IngestOK(t, f.s, tenant.Secret, harness.ChunkReadBody("1", "09:00:00", []string{"c-1"}, []string{harness.HexHash("1")}))
	return pdfEnv{tenant: tenant, cred: harness.OwnerCredential(t, tenant)}
}

// chainOf is the graph from the item of the read, with extra query parameters.
func (f *freshnessSuite) chainOf(t *testing.T, env pdfEnv, read, extra string) provGraph {
	t.Helper()
	return itemChain(t, f.s, env.cred, env.tenant, read, extra)
}

// verdict is the chunk validity and the stale context of an item, as the turn page gives them.
type verdict struct {
	Validity           string
	ValidityReasonCode string
	SourceState        string
	SourceReasonCode   string
}

// lineageOf is the verdict of the item of the read "1".
func (f *freshnessSuite) lineageOf(t *testing.T, env pdfEnv) verdict {
	t.Helper()
	turnRef, _ := readTurnOf(t, f.s, env.cred, env.tenant, "1")
	turn := harness.TurnOf(t, f.s, env.cred, env.tenant, turnRef)
	call := harness.First(t, turn.ToolCalls, "tool calls")
	l := harness.First(t, call.ContextItems, "context items").Lineage
	return verdict{l.Validity, l.ValidityReasonCode, l.SourceState, l.SourceReasonCode}
}

// stepIDOf is the id of a step node (a step or an ingest.* span): its span_ref.
func stepIDOf(t *testing.T, tenant harness.Tenant, spanID string) string {
	t.Helper()
	return harness.First(t, harness.Rows[string](t, `select span_ref from span
		where environment_id = $1 and span_id = $2 and (step_name is not null or step_kind is not null)`, tenant.EnvironmentID, spanID),
		"step "+spanID)
}

// assertChain fails unless the graph has a chain with the state and the reason.
func assertChain(t *testing.T, what string, g provGraph, state, reason string) chain {
	t.Helper()
	c := harness.Deref(t, g.Chain, what+": chain")
	if c.State != state || c.Reason != reason {
		t.Errorf("%s: chain %s/%s, want %s/%s", what, c.State, c.Reason, state, reason)
	}
	return c
}

func (f *freshnessSuite) newerVersion(t *testing.T) {
	// The base: nothing newer anywhere.
	base := f.scenario(t, "pv-uc19-base", false)
	g0 := f.chainOf(t, base, "1", "")
	at := harness.ScenarioDay + "T09:00:00.000Z"
	harness.Equal(t, "chain of the base", harness.Deref(t, g0.Chain, "chain"), chain{
		State: "current", Reason: "judged_current", At: &at, StaleNodeIDs: []string{}, Gaps: []chainGap{},
	})
	harness.Equal(t, "atRead of the base", g0.artifactNamed(t, "c-1").AtRead, &atRead{State: "current", Reason: "latest_at_read"})
	lineage0 := f.lineageOf(t, base)
	// The walk cut at depth 1: unknown, chain_cut.
	assertChain(t, "depth 1", f.chainOf(t, base, "1", "&depth=1"), "unknown", "chain_cut")

	f.checkWrittenBeforeRead(t, lineage0)
	f.checkPlainAndMixed(t)
	f.checkDeleted(t)
	f.checkAmbiguous(t)
}

// checkWrittenBeforeRead checks a second ocr that wrote t-1@T2 before the read: the text link is stale and the row of
// the turn is the same; and the cases of a write after the read, in the same ms, and of a version back to v1.
func (f *freshnessSuite) checkWrittenBeforeRead(t *testing.T, lineage0 verdict) {
	before := f.scenario(t, "pv-uc19-before", false, harness.RequestBody("svc", ocrAgain("08:30:00", "T2", 0)))
	g1 := f.chainOf(t, before, "1", "")
	t1 := g1.artifactNamed(t, "t-1")
	c := assertChain(t, "newer version", g1, "stale", "newer_version")
	harness.Equal(t, "stale nodes", c.StaleNodeIDs, []string{t1.ID})
	harness.Equal(t, "unjudged", c.Unjudged, 0)
	read := harness.Deref(t, t1.AtRead, "atRead of t-1")
	harness.Equal(t, "atRead", [2]string{read.State, read.Reason}, [2]string{"stale", "newer_version"})
	harness.Equal(t, "newer at", harness.Deref(t, read.NewerAt, "newerAt"), harness.ScenarioDay+"T08:30:01.000Z")
	// The newer version names the step that wrote it, by the id of a step node.
	harness.Equal(t, "newer step", harness.Deref(t, read.NewerStepID, "newerStepId"), "step:"+stepIDOf(t, before.tenant, harness.SpanOf(6)))
	harness.Equal(t, "verdict", f.lineageOf(t, before), lineage0)
	// start=artifact has no chain and no atRead.
	art := provenance(t, f.s, before.cred, before.tenant, "start=artifact&kind=chunk&ref=c-1")
	if art.Chain != nil {
		t.Errorf("start=artifact has a chain: %+v", art.Chain)
	}
	for _, n := range art.nodesOf("artifact") {
		if n.AtRead != nil {
			t.Errorf("start=artifact: %s has atRead %+v", n.ID, n.AtRead)
		}
	}
	// Forward from the item holds its descendants, not what the agent read: no chain.
	if fwd := f.chainOf(t, before, "1", "&direction=forward"); fwd.Chain != nil {
		t.Errorf("forward from the item has a chain: %+v", fwd.Chain)
	}

	// After the read: current.
	after := f.scenario(t, "pv-uc19-after", false, harness.RequestBody("svc", ocrAgain("09:30:00", "T2", 0)))
	assertChain(t, "after the read", f.chainOf(t, after, "1", ""), "current", "judged_current")
	// A write of d-1 0.5 ms after the read start (a span that ends at 09:00:00.0005): only the 1 ms floor counts it before the read.
	same := f.scenario(t, "pv-uc19-same", false, harness.PipelineBody(harness.PipelineSpan{
		Name: "ingest.parse", Service: "corpus", Trace: 9, Span: 12, At: "09:00:00", AtMicros: 500, SourceID: "d-1", SourceHash: harness.HexHash("d"),
	}))
	assertChain(t, "same ms", f.chainOf(t, same, "1", ""), "stale", "newer_version")
	// v1, v2, v1 again before the read: the last write of the version is the latest, so it is current.
	back := f.scenario(t, "pv-uc19-back", false,
		harness.RequestBody("svc", ocrAgain("08:30:00", "T2", 0)), harness.RequestBody("svc", ocrAgain("08:45:00", "T1", 1)))
	gBack := f.chainOf(t, back, "1", "")
	assertChain(t, "back to v1", gBack, "current", "judged_current")
	text := harness.Deref(t, gBack.artifactNamed(t, "t-1").AtRead, "atRead of t-1")
	harness.Equal(t, "atRead of t-1", [2]string{text.State, text.Reason}, [2]string{"current", "latest_at_read"})
}

// checkPlainAndMixed checks the chains that cannot be judged: a plain value, and a label written after a hash.
func (f *freshnessSuite) checkPlainAndMixed(t *testing.T) {
	// A plain value between two steps has no version: it does not block current, it is counted.
	plain := f.scenario(t, "pv-uc19-plain", true)
	c := assertChain(t, "plain value", f.chainOf(t, plain, "1", ""), "current", "judged_current")
	harness.Equal(t, "unjudged", c.Unjudged, 1)
	// A label written after a hash cannot be ordered against it: unknown, not stale (I3).
	mixed := f.scenario(t, "pv-uc19-mixed", false, harness.PipelineBody(harness.PipelineSpan{
		Name: "ingest.parse", Service: "parser", Trace: 8, Span: 10, At: "08:35:00", SourceID: "d-1", SourceVersion: "v1",
	}))
	g3 := f.chainOf(t, mixed, "1", "")
	read := harness.Deref(t, g3.artifactNamed(t, "d-1").AtRead, "atRead of d-1")
	harness.Equal(t, "atRead of d-1", [2]string{read.State, read.Reason}, [2]string{"unknown", "unclear_later_write"})
	assertChain(t, "mixed", g3, "unknown", "unclear")
}

// checkDeleted checks the document deleted by another service before the read, and a delete at the same instant as the
// last write of the version, which wins.
func (f *freshnessSuite) checkDeleted(t *testing.T) {
	del := func(at string) pdfEnv {
		return f.scenario(t, "pv-uc19-del", false, harness.PipelineBody(harness.PipelineSpan{
			Name: "ingest.delete", Service: "cleaner", Trace: 7, Span: 9, At: at, SourceID: "d-1",
		}))
	}
	deleted := del("08:40:00")
	g2 := f.chainOf(t, deleted, "1", "")
	c := assertChain(t, "deleted", g2, "stale", "deleted")
	harness.Equal(t, "stale nodes", c.StaleNodeIDs, []string{g2.artifactNamed(t, "d-1").ID})
	read := harness.Deref(t, g2.artifactNamed(t, "d-1").AtRead, "atRead of d-1")
	harness.Equal(t, "atRead of d-1", [4]any{read.State, read.Reason, read.NewerVersionLabel, read.NewerStepID},
		[4]any{"stale", "deleted", (*string)(nil), (*string)(nil)})
	assertChain(t, "delete at the same instant", f.chainOf(t, del("08:00:01"), "1", ""), "stale", "deleted")
}

// checkAmbiguous checks that an item that matches two artifacts is ambiguous_item, and one with no id is in no graph.
func (f *freshnessSuite) checkAmbiguous(t *testing.T) {
	amb := f.scenario(t, "pv-uc19-amb", false)
	harness.IngestOK(t, f.s, amb.tenant.Secret, upsertBody("c-9", harness.HexHash("1"), "idx-a", 11))
	harness.IngestOK(t, f.s, amb.tenant.Secret, upsertBody("c-9", harness.HexHash("2"), "idx-b", 12))
	harness.IngestOK(t, f.s, amb.tenant.Secret, harness.ChunkReadBody("3", "09:02:00", []string{"c-9"}, []string{""}))
	harness.IngestOK(t, f.s, amb.tenant.Secret, harness.ChunkReadBody("4", "09:03:00", []string{""}, []string{""}))
	c := assertChain(t, "ambiguous item", f.chainOf(t, amb, "3", ""), "unknown", "ambiguous_item")
	harness.Equal(t, "gaps", c.Gaps, []chainGap{})
	if g := f.chainOf(t, amb, "4", ""); g.Chain != nil {
		t.Errorf("an item with no id has a chain: %+v", g.Chain)
	}
}
