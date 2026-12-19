//go:build integration

package analytics

import (
	"encoding/base64"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

type provenanceSuite struct {
	s *harness.Server
}

func TestProvenance(t *testing.T) {
	p := &provenanceSuite{s: harness.StartServer(t)}
	t.Run("the chain of a retrieved chunk goes back to its document and step; no ingest.chunk gives an unobserved link; a record; a collision; an item with no id is in no chain", p.chainOfChunk)
	t.Run("runs of a pipeline with a retried step, a child, a failed run and a run of a trace; the run graph forward, groups and limits; a replaced version", p.runs)
	t.Run("a plain value between two steps joins them: the walk goes on in both directions and the bounds report no cut", p.plainValue)
	t.Run("a call inside a step is no App call; one in a trace with no step is; the step lists its own", p.appCalls)
	t.Run("the calls of an App call group page through rows that arrive in the same millisecond with no row skipped or repeated", p.appCallPaging)
	t.Run("the turn of an agent inside a step names its step and run; a tool call carries its span", p.turnInStep)
}

func (p *provenanceSuite) chainOfChunk(t *testing.T) {
	tenant := harness.SeedTenant(t, "pv-uc15")
	cred := harness.OwnerCredential(t, tenant)
	h1, h2, h4 := harness.HexHash("1"), harness.HexHash("2"), harness.HexHash("4")
	// The chunk is made in trace 1 (parse, chunk) and written in trace 2 (upsert). A chunk no ingest.chunk names: only
	// the declared source keys of its upsert say where it came from. A record written by data.write; a chunk id live
	// with two hashes in two indexes.
	for _, span := range []harness.PipelineSpan{
		{Name: "ingest.parse", Service: "parser", Trace: 1, Span: 1, At: "08:00:00", SourceID: "doc-1", SourceVersion: "v1", SourceHash: harness.HexHash("a")},
		{Name: "ingest.chunk", Service: "splitter", Trace: 1, Span: 2, At: "08:01:00", SourceID: "doc-1", SourceVersion: "v1", IDs: []string{"c-1"}, Hashes: []string{h1}},
		{Name: "ingest.upsert", Service: "idx-a", Trace: 2, Span: 3, At: "08:02:00", SourceID: "doc-1", SourceVersion: "v1", IDs: []string{"c-1"}, Hashes: []string{h1}},
		{Name: "ingest.upsert", Service: "idx-a", Trace: 3, Span: 4, At: "08:03:00", SourceID: "doc-2", SourceVersion: "v1", IDs: []string{"c-2"}, Hashes: []string{h2}},
		{Name: "data.write", Service: "crm-sync", Trace: 4, Span: 5, At: "08:04:00", Record: &harness.RecordWrite{Source: "crm", IDs: []string{"1003"}, Versions: []string{"8"}}},
		{Name: "ingest.upsert", Service: "idx-a", Trace: 5, Span: 6, At: "08:05:00", IDs: []string{"c-9"}, Hashes: []string{h1}},
		{Name: "ingest.upsert", Service: "idx-b", Trace: 6, Span: 7, At: "08:06:00", IDs: []string{"c-9"}, Hashes: []string{h2}},
	} {
		harness.IngestOK(t, p.s, tenant.Secret, harness.PipelineBody(span))
	}
	// The reads: c-1 by id and hash, c-2, c-9 with no hash, an item with neither id nor hash, a hash-only item.
	for _, read := range []struct {
		label, at, id, hash string
	}{{"1", "09:00:00", "c-1", h1}, {"2", "09:01:00", "c-2", h2}, {"3", "09:02:00", "c-9", ""}, {"4", "09:03:00", "", ""}, {"5", "09:04:00", "", h4}} {
		harness.IngestOK(t, p.s, tenant.Secret, harness.ChunkReadBody(read.label, read.at, []string{read.id}, []string{read.hash}))
	}
	harness.IngestOK(t, p.s, tenant.Secret, harness.RequestBody("crm-agent",
		harness.AgentSpan(harness.AgentOptions{
			Agent: "crm",
			Trace: 20, Span: 1, At: "09:05:00",
			Attributes: []harness.KeyValue{harness.Attribute("gen_ai.conversation.id", "s-6")},
		}),
		harness.ToolSpan(harness.ToolOptions{
			Tool:  "lookup",
			Trace: 20, Span: 2, Parent: 1, At: "09:05:00", From: 100, To: 500,
			Attributes: []harness.KeyValue{
				harness.Attribute("ctxflow.data.source", "crm"),
				harness.StringList("ctxflow.data.record_ids", []string{"1003"}),
				harness.StringList("ctxflow.data.record_versions", []string{"8"}),
			},
		}),
	))

	p.chunkWithDocument(t, tenant, cred, h1)
	p.chunkWithoutIngestChunk(t, tenant, cred, h2)
	p.recordChain(t, tenant, cred)
	p.ambiguousChunk(t, tenant, cred, h1, h2)
	// An item with no id and no hash is in no chain; one with a hash nobody wrote is in none either.
	for _, label := range []string{"4", "5"} {
		none := itemChain(t, p.s, cred, tenant, label, "")
		harness.Equal(t, "start of read "+label, none.matchText(), "none")
		harness.Equal(t, "nodes of read "+label, len(none.Nodes), 0)
		harness.Equal(t, "edges of read "+label, len(none.Edges), 0)
	}
	p.refusedQueries(t, tenant, cred)
}

// chunkWithDocument checks c-1: document@v -> (ingest.chunk) -> chunk@h -> (ingest.upsert) -> chunk@h -> turn, declared.
// The chunk@h is one node, so the upsert is a 2-cycle on it (the graph contract allows a back edge); the unobserved
// link the upsert's declared source keys give is hidden because a declared route joins the same versions.
func (p *provenanceSuite) chunkWithDocument(t *testing.T, tenant harness.Tenant, cred harness.Credential, h1 string) {
	c1 := itemChain(t, p.s, cred, tenant, "1", "")
	harness.Equal(t, "start", c1.matchText(), "version")
	harness.Equal(t, "instrumented", c1.Instrumented, true)
	chunk := fmt.Sprintf("chunk:c-1@h:%s* (current)", h1)
	doc := "document:doc-1@v:v1 (current)"
	nodes, edges := graphShape(c1)
	wantNodes := []string{chunk, doc, "step ingest.chunk", "step ingest.parse", "step ingest.upsert", "turn"}
	wantEdges := []string{
		chunk + " > step ingest.upsert [declared]", chunk + " > turn [version]", doc + " > step ingest.chunk [declared]",
		"step ingest.chunk > " + chunk + " [declared]", "step ingest.parse > " + doc + " [declared]", "step ingest.upsert > " + chunk + " [declared]",
	}
	slices.Sort(wantNodes)
	slices.Sort(wantEdges)
	harness.Equal(t, "nodes", nodes, wantNodes)
	harness.Equal(t, "edges", edges, wantEdges)
	harness.Equal(t, "bounds", c1.Bounds, provBounds{Depth: 6})
}

// statusCase is a path and the status it answers.
type statusCase struct {
	path   string
	status int
}

// chunkWithoutIngestChunk checks c-2: no ingest.chunk in any trace: the link document -> chunk is unobserved and has no
// step node.
func (p *provenanceSuite) chunkWithoutIngestChunk(t *testing.T, tenant harness.Tenant, cred harness.Credential, h2 string) {
	c2 := itemChain(t, p.s, cred, tenant, "2", "")
	_, edges := graphShape(c2)
	link := fmt.Sprintf("document:doc-2@v:v1 > chunk:c-2@h:%s* (current) [unobserved]", h2)
	if !slices.Contains(edges, link) {
		t.Errorf("no edge %q in %v", link, edges)
	}
	var steps []string
	for _, n := range c2.nodesOf("step") {
		steps = append(steps, nodeLabel(n))
	}
	harness.Equal(t, "step nodes", steps, []string{"step ingest.upsert"})
}

// recordChain checks the record the tool read: record@v:8 <- data.write.
func (p *provenanceSuite) recordChain(t *testing.T, tenant harness.Tenant, cred harness.Credential) {
	record := itemChain(t, p.s, cred, tenant, "6", "")
	harness.Equal(t, "start", record.matchText(), "version")
	nodes, edges := graphShape(record)
	harness.Equal(t, "nodes", nodes, []string{"record:crm/1003@v:8* (current)", "step data.write", "turn"})
	harness.Equal(t, "edges", edges, []string{
		"record:crm/1003@v:8* (current) > turn [version]", "step data.write > record:crm/1003@v:8* (current) [declared]",
	})
}

// ambiguousChunk checks c-9 with no hash, which is live with two hashes in two indexes: both versions are candidates.
func (p *provenanceSuite) ambiguousChunk(t *testing.T, tenant harness.Tenant, cred harness.Credential, h1, h2 string) {
	c9 := itemChain(t, p.s, cred, tenant, "3", "")
	harness.Equal(t, "start", c9.matchText(), "ambiguous")
	var starts []string
	var candidates []int
	for _, n := range c9.startArtifacts() {
		starts = append(starts, nodeLabel(n))
		candidates = append(candidates, harness.Deref(t, n.Ambiguous, "ambiguous of "+n.ID).Candidates)
	}
	slices.Sort(starts)
	harness.Equal(t, "start nodes", starts, []string{fmt.Sprintf("chunk:c-9@h:%s* (current)", h1), fmt.Sprintf("chunk:c-9@h:%s* (current)", h2)})
	harness.Equal(t, "candidates of each node", candidates, []int{2, 2})
	consumptions := 0
	for _, e := range c9.Edges {
		if e.Kind == "consumption" {
			consumptions++
		}
	}
	harness.Equal(t, "consumption edges", consumptions, 2)
}

// refusedQueries checks that a turn, call or rank that does not exist is a 404, and a malformed query a 400.
func (p *provenanceSuite) refusedQueries(t *testing.T, tenant harness.Tenant, cred harness.Credential) {
	api := tenant.API()
	base := api + "/provenance?start=item"
	turnRef, call := readTurnOf(t, p.s, cred, tenant, "1")
	cursor := func(parts ...string) string {
		return base64.RawURLEncoding.EncodeToString([]byte(harness.JSON(t, parts)))
	}
	cases := []statusCase{
		{base + "&turn=nope&call=" + call + "&rank=0", 404},
		{base + "&turn=" + turnRef + "&call=nope&rank=0", 404},
		{base + "&turn=" + turnRef + "&call=" + call + "&rank=99", 404},
		{base + "&turn=" + turnRef + "&call=" + call, 400},
		{api + "/provenance?start=artifact&kind=chunk&ref=nope", 404},
		{api + "/provenance?start=artifact&kind=chunk&ref=c-1&version=v:nope", 404},
		{api + "/provenance?start=run&run=nope", 404},
		{api + "/provenance?start=run&run=x&depth=13", 400},
		{api + "/pipelines/nope", 404},
	}
	for _, time := range []string{"foo 1", "1", "2026-02-30 10:00:00+00"} {
		cases = append(cases, statusCase{api + "/pipelines?" + harness.Window + "&cursor=" + cursor(time, strings.Repeat("a", 22)), 400})
	}
	// A run ref is free text (the raw pipeline id): "x y" is a valid ref in a cursor.
	cases = append(cases, statusCase{api + "/pipelines?" + harness.Window + "&cursor=" + cursor("2026-11-18 18:24:05.729+00", "x y"), http.StatusOK})
	for _, c := range cases {
		harness.Equal(t, c.path, harness.Get(t, p.s, cred, c.path).Status, c.status)
	}
}
