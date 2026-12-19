//go:build integration

package projection

import (
	"cmp"
	"slices"
	"strings"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// longChunkID is a chunk id over 256 characters: it is stored bounded, as sha256:<hex>.
var longChunkID = strings.Repeat("L", 300)

// documentRow is the document an ingest span names by its declared source keys, by trace.
type documentRow struct {
	TraceID  string `db:"trace_id"`
	Document string `db:"document"`
}

// chunkRow is a chunk id of an ingest span (span_chunk), with the step that named it (none for a span with no step name).
type chunkRow struct {
	Step     *string `db:"step"`
	ChunkID  string  `db:"chunk_id"`
	TextHash *string `db:"text_hash"`
}

// documentsOf is the documents the ingest spans of the environment name by their declared source keys
// (direction = 'document'), by trace.
func documentsOf(t *testing.T, tenant harness.Tenant) []documentRow {
	t.Helper()
	return harness.Rows[documentRow](t, `
		select distinct s.trace_id, r.artifact_ref || '@' || coalesce('v:' || r.version_label, 'h:' || r.version_hash, '') as document
		from span_artifact_ref r join span s on s.id = r.span_id
		where r.tenant_id = $1 and r.project_id = $2 and r.environment_id = $3 and r.direction = 'document'
		order by 1, 2`, tenant.TenantID, tenant.ProjectID, tenant.EnvironmentID)
}

// chunksOf is the chunk ids of the ingest spans of the environment, in list order.
func chunksOf(t *testing.T, tenant harness.Tenant) []chunkRow {
	t.Helper()
	return harness.Rows[chunkRow](t, `
		select s.step_name as step, c.chunk_id, c.text_hash
		from span_chunk c join span s on s.id = c.span_id
		where c.tenant_id = $1 and c.project_id = $2 and c.environment_id = $3
		order by s.trace_id, s.span_id, c.position`, tenant.TenantID, tenant.ProjectID, tenant.EnvironmentID)
}

// stepSummary is a step of the environment as [trace, name, status].
func stepSummary(s harness.StepRow) [3]string { return [3]string{s.TraceRef, s.Name, s.Status} }

// edgeEnd is the artifact an edge names: its input, else its output.
func edgeEnd(e harness.EdgeRow) string { return cmp.Or(e.Input, e.Output) }

// artifactSuite is the server the artifact cases post their ingest spans to.
type artifactSuite struct{ s *harness.Server }

func TestIngestArtifacts(t *testing.T) {
	a := &artifactSuite{s: harness.StartServer(t)}
	t.Run("a chunk step and an upsert step of two traces name the same chunks; a document named by declared source only; a delete without ids", a.chunkAndUpsert)
	t.Run("a failed ingest span is a failed step that keeps its inputs", a.failedSteps)
	t.Run("embed: a step with ids gives 3 inputs and 3 outputs", a.embed)
	t.Run("a body posted twice gives one step and the same artifacts (a resent span)", a.resent)
}

func (a *artifactSuite) chunkAndUpsert(t *testing.T) {
	tenant := harness.SeedTenant(t, "art-uc1")
	h1, h2, h3, sourceHash := harness.HashText("1"), harness.HashText("2"), harness.HashText("3"), harness.HashText("a")
	// Job 1 (trace 1): parse and chunk the document. Job 2 (trace 2): upsert, no declared source.
	harness.IngestOK(t, a.s, tenant.Secret, harness.PipelineBody(
		harness.PipelineSpan{
			Name: "ingest.parse", Service: "chunker", Trace: 1, Span: 1, At: "08:00:00",
			SourceID: "doc-1", SourceVersion: "v1", SourceHash: sourceHash,
		},
		harness.PipelineSpan{
			Name: "ingest.chunk", Service: "chunker", Trace: 1, Span: 2, At: "08:00:01",
			SourceID: "doc-1", SourceVersion: "v1", IDs: []string{"c-1", "c-2"}, Hashes: []string{h1, h2},
		}))
	harness.IngestOK(t, a.s, tenant.Secret, harness.PipelineBody(harness.PipelineSpan{
		Name: "ingest.upsert", Service: "indexer", Trace: 2, Span: 3, At: "08:00:05", IDs: []string{"c-1", "c-2"}, Hashes: []string{h1, h2},
	}))
	harness.Equal(t, "steps", harness.Pluck(harness.StepsOf(t, tenant), stepSummary), [][3]string{
		{harness.TraceOf(1), "ingest.parse", "ok"},
		{harness.TraceOf(1), "ingest.chunk", "ok"},
		{harness.TraceOf(2), "ingest.upsert", "ok"},
	})

	// The chunk step takes the document and makes the chunks; the upsert names the same chunk versions.
	edges := harness.EdgesOf(t, tenant)
	chunkStep := harness.Pluck(slices.DeleteFunc(slices.Clone(edges), func(e harness.EdgeRow) bool { return e.Step != "ingest.chunk" }), edgeEnd)
	slices.Sort(chunkStep)
	harness.Equal(t, "ends of the chunk step", chunkStep,
		[]string{"chunk:c-1@h:" + h1, "chunk:c-2@h:" + h2, "document:doc-1@v:v1"})
	// An upsert gives input -> step and step -> output, for each of its two chunks.
	type ends struct{ Input, Output string }
	harness.Equal(t, "edges of the upsert", harness.Pluck(harness.EdgesOfTrace(edges, harness.TraceOf(2)), func(e harness.EdgeRow) ends {
		return ends{e.Input, e.Output}
	}), []ends{
		{"", "chunk:c-1@h:" + h1},
		{"", "chunk:c-2@h:" + h2},
		{"chunk:c-1@h:" + h1, ""},
		{"chunk:c-2@h:" + h2, ""},
	})

	// An upsert with declared source names its document apart from its lists. An id over 256 characters is stored
	// bounded, as sha256:<hex>.
	harness.IngestOK(t, a.s, tenant.Secret, harness.PipelineBody(harness.PipelineSpan{
		Name: "ingest.upsert", Service: "indexer", Trace: 3, Span: 4, At: "08:10:00", SourceID: "doc-2", SourceVersion: "v1",
		IDs: []string{"c-3", longChunkID}, Hashes: []string{h3, h3},
	}))
	harness.Equal(t, "documents", documentsOf(t, tenant), []documentRow{{TraceID: harness.TraceOf(3), Document: "doc-2@v:v1"}})
	bounded := slices.DeleteFunc(chunksOf(t, tenant), func(c chunkRow) bool { return !strings.HasPrefix(c.ChunkID, "sha256:") })
	harness.Equal(t, "text hash of the bounded chunk", harness.Deref(t, harness.Only(t, bounded, "bounded chunks").TextHash, "text_hash"), h3)

	// Deleting a whole document names no chunk: the step is recorded, with no chunk row.
	harness.IngestOK(t, a.s, tenant.Secret, harness.PipelineBody(harness.PipelineSpan{
		Name: "ingest.delete", Service: "cleaner", Trace: 5, Span: 7, At: "08:20:00", SourceID: "doc-2",
	}))
	deletes := slices.DeleteFunc(harness.StepsOf(t, tenant), func(s harness.StepRow) bool { return s.TraceRef != harness.TraceOf(5) })
	harness.Equal(t, "the delete step", stepSummary(harness.Only(t, deletes, "steps of trace 5")), [3]string{harness.TraceOf(5), "ingest.delete", "ok"})
	if rows := slices.DeleteFunc(chunksOf(t, tenant), func(c chunkRow) bool { return c.Step == nil || *c.Step != "ingest.delete" }); len(rows) != 0 {
		t.Errorf("chunk rows of the delete step: %+v, want none", rows)
	}
}

func (a *artifactSuite) failedSteps(t *testing.T) {
	tenant := harness.SeedTenant(t, "art-uc2")
	h1, h2 := harness.HashText("1"), harness.HashText("2")
	for _, span := range []harness.PipelineSpan{
		{
			Name: "ingest.chunk", Service: "indexer", Trace: 10, Span: 10, At: "08:00:00", Failed: true,
			SourceID: "doc-9", SourceVersion: "v1", IDs: []string{"c-f1"}, Hashes: []string{h1},
		},
		{Name: "ingest.upsert", Service: "indexer", Trace: 10, Span: 11, At: "08:00:01", IDs: []string{"c-f1"}, Hashes: []string{h1}},
		{Name: "ingest.upsert", Service: "indexer", Trace: 11, Span: 12, At: "08:10:00", Failed: true, IDs: []string{"c-g1"}, Hashes: []string{h2}},
		{
			Name: "ingest.parse", Service: "chunker", Trace: 12, Span: 13, At: "08:20:00", Failed: true,
			SourceID: "doc-8", SourceVersion: "v1", SourceHash: harness.HashText("a"),
		},
		{
			Name: "data.write", Service: "orders-pipeline", Trace: 13, Span: 14, At: "08:30:00", Failed: true,
			Record: &harness.PipelineRecord{Source: "crm", IDs: []string{"1003"}, Versions: []string{"8"}},
		},
		{Name: "ingest.delete", Service: "indexer", Trace: 14, Span: 15, At: "08:40:00", Failed: true, IDs: []string{"c-f1"}},
	} {
		harness.IngestOK(t, a.s, tenant.Secret, harness.PipelineBody(span))
	}
	names := harness.Pluck(harness.StepsOf(t, tenant), func(s harness.StepRow) string { return s.Name + "/" + s.Status })
	slices.Sort(names)
	harness.Equal(t, "steps", names, []string{
		"data.write/failed", "ingest.chunk/failed", "ingest.delete/failed", "ingest.parse/failed", "ingest.upsert/failed", "ingest.upsert/ok",
	})
	failed := slices.DeleteFunc(harness.EdgesOf(t, tenant), func(e harness.EdgeRow) bool { return e.Status != "failed" || e.Input == "" })
	inputs := harness.Pluck(failed, func(e harness.EdgeRow) string { return e.Step + ":" + e.Input })
	slices.Sort(inputs)
	// The inputs the span declared are edges into the step; the delete names no hash: the version is unknown.
	harness.Equal(t, "inputs of the failed steps", inputs, []string{
		"ingest.chunk:document:doc-9@v:v1",
		"ingest.delete:chunk:c-f1",
		"ingest.upsert:chunk:c-g1@h:" + h2,
	})
}

func (a *artifactSuite) embed(t *testing.T) {
	tenant := harness.SeedTenant(t, "art-embed")
	harness.IngestOK(t, a.s, tenant.Secret, harness.PipelineBody(harness.PipelineSpan{
		Name: "ingest.embed", Service: "embedder", Trace: 60, Span: 60, At: "08:00:00",
		IDs: []string{"e-1", "e-2", "e-3"}, Hashes: []string{harness.HashText("1"), harness.HashText("2"), harness.HashText("3")},
	}))
	rows := harness.EdgesOf(t, tenant)
	if len(rows) != 6 {
		t.Errorf("%d edges, want 6: %+v", len(rows), rows)
	}
	harness.Equal(t, "shape of ingest.embed", harness.ShapeOf(rows, "ingest.embed"), harness.StepShape{Inputs: 3, Outputs: 3})
}

func (a *artifactSuite) resent(t *testing.T) {
	tenant := harness.SeedTenant(t, "art-dup")
	body := harness.PipelineBody(harness.PipelineSpan{
		Name: "ingest.upsert", Service: "indexer", Trace: 70, Span: 70, At: "08:00:00", SourceID: "doc-d",
		IDs: []string{"c-d1", "c-d2"}, Hashes: []string{harness.HashText("1"), harness.HashText("2")},
	})
	harness.IngestOK(t, a.s, tenant.Secret, body)
	once := harness.EdgesOf(t, tenant)
	harness.IngestOK(t, a.s, tenant.Secret, body)
	if steps := harness.StepsOf(t, tenant); len(steps) != 1 {
		t.Errorf("%d steps after the resend, want 1: %+v", len(steps), steps)
	}
	harness.Equal(t, "edges after the resend", harness.EdgesOf(t, tenant), once)
	// 2 inputs and 2 outputs.
	if len(once) != 4 {
		t.Errorf("%d edges, want 4: %+v", len(once), once)
	}
}
