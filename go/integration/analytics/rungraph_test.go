//go:build integration

package analytics

import (
	"fmt"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

type runGraphSuite struct {
	s *harness.Server
}

func TestRunGraph(t *testing.T) {
	g := &runGraphSuite{s: harness.StartServer(t)}
	t.Run("builds nodes, data and order edges, items and the item path", g.buildsGraph)
	t.Run("drops the edge of a step to itself and marks the edges of a container", g.containerEdges)
	t.Run("answers NOT_FOUND for an unknown run or item, and does not cross tenants", g.notFound)
	t.Run("a step that took two items is a consumer of both; truncation is false when nothing was cut", g.consumers)
}

type runGraph struct {
	Truncated bool `json:"truncated"`
	Nodes     []struct {
		ID     string  `json:"id"`
		Parent *string `json:"parent"`
	} `json:"nodes"`
	Edges []runGraphEdge `json:"edges"`
}

type runGraphEdge struct {
	ID        string              `json:"id"`
	Kind      string              `json:"kind"`
	From      string              `json:"from"`
	To        string              `json:"to"`
	Items     []harness.KindCount `json:"items"`
	Container bool                `json:"container"`
}

type runItem struct {
	Ref        string   `json:"ref"`
	ProducedBy []string `json:"producedBy"`
	ConsumedBy []string `json:"consumedBy"`
}

type runItems struct {
	Items      []runItem           `json:"items"`
	Kinds      []harness.KindCount `json:"kinds"`
	NextCursor *string             `json:"nextCursor"`
	Truncated  bool                `json:"truncated"`
}

type runItemPath struct {
	Nodes []string `json:"nodes"`
	Ends  []struct {
		Node string `json:"node"`
		Kind string `json:"kind"`
	} `json:"ends"`
	Executions []struct{} `json:"executions"`
	Items      []struct {
		Kind string `json:"kind"`
	} `json:"items"`
}

// refs lists the refs of the items.
func (p runItems) refs() []string {
	out := make([]string, len(p.Items))
	for i, it := range p.Items {
		out[i] = it.Ref
	}
	return out
}

// artifactOf is a declared artifact of the kind with a hash made of its id.
func artifactOf(kind, id string) harness.StepArtifact {
	return harness.StepArtifact{Kind: kind, ID: id, Hash: "h-" + id}
}

func artifactsOf(kind string, ids ...string) []harness.StepArtifact {
	out := make([]harness.StepArtifact, len(ids))
	for i, id := range ids {
		out[i] = artifactOf(kind, id)
	}
	return out
}

// seedSiteRun posts one ingest-page run: steps under a non-step ingest.run span, with split-chunks of 0 ms that starts
// with embed-chunks.
func (g *runGraphSuite) seedSiteRun(t *testing.T, tenant harness.Tenant) {
	t.Helper()
	pl := &harness.Pipeline{ID: "site-1", Name: "ingest-site"}
	step := func(name string, span, from, to int, in, out []harness.StepArtifact) harness.OTLPSpan {
		return harness.StepSpan(harness.StepOptions{Name: name, Trace: 1, Span: span, Parent: 2, From: from, To: to, Pipeline: pl, Inputs: in, Outputs: out})
	}
	harness.IngestSpans(t, g.s, tenant,
		harness.StepSpan(harness.StepOptions{Name: "ingest-site", Trace: 1, Span: 1, From: 0, To: 9000, Pipeline: pl}),
		harness.NewSpan(harness.SpanOptions{Name: "ingest.run", Trace: 1, Span: 2, Parent: 1, From: 0, To: 9000}),
		step("fetch-page", 3, 100, 200, nil, artifactsOf("page", "p1")),
		step("extract-sections", 4, 300, 400, artifactsOf("page", "p1"), artifactsOf("section", "s1", "s2")),
		step("split-chunks", 5, 500, 500, artifactsOf("section", "s1", "s2"), artifactsOf("chunk", "c1", "c2", "c3")),
		step("embed-chunks", 6, 500, 700, artifactsOf("chunk", "c1", "c2"), nil),
		step("upsert-vectors", 8, 600, 650, nil, nil),
		// A record write is no step: its records belong to the step it runs in.
		harness.NewSpan(harness.SpanOptions{Name: "data.write", Trace: 1, Span: 9, Parent: 8, From: 610, To: 640, Attributes: []harness.KeyValue{
			harness.Attribute("ctxflow.data.operation", "write"), harness.Attribute("ctxflow.data.source", "kv:citix"),
			harness.StringList("ctxflow.data.record_ids", []string{"idx:u1"}), harness.StringList("ctxflow.data.record_versions", []string{"1"}),
		}}),
		step("write-manifest", 7, 800, 900, nil, nil),
	)
}

// edgeLines is the edges as "kind from>to items container".
func edgeLines(edges []runGraphEdge) []string {
	var out []string
	for _, e := range edges {
		items := []string{}
		for _, i := range e.Items {
			items = append(items, fmt.Sprintf("%s=%d", i.Kind, i.Count))
		}
		out = append(out, fmt.Sprintf("%s %s>%s [%s] %t", e.Kind, e.From, e.To, strings.Join(items, ","), e.Container))
	}
	return out
}

func (g *runGraphSuite) buildsGraph(t *testing.T) {
	tenant := harness.SeedTenant(t, "rt-step-graph")
	cred := harness.OwnerCredential(t, tenant)
	api := tenant.API() + "/pipelines/site-1"
	g.seedSiteRun(t, tenant)

	graph := harness.OK[runGraph](t, harness.Get(t, g.s, cred, api+"/graph"))
	harness.Equal(t, "truncated", graph.Truncated, false)
	// The parent of the 0 ms step is the step above ingest.run, not its next sibling.
	parents := map[string]*string{}
	for _, n := range graph.Nodes {
		parents[n.ID] = n.Parent
	}
	harness.Equal(t, "parents", parents, map[string]*string{
		"ingest-site": nil, "fetch-page": new("ingest-site"), "extract-sections": new("ingest-site"), "split-chunks": new("ingest-site"),
		"embed-chunks": new("ingest-site"), "upsert-vectors": new("ingest-site"), "write-manifest": new("ingest-site"),
	})
	harness.Equal(t, "edges", edgeLines(graph.Edges), []string{
		"data extract-sections>split-chunks [section=2] false",
		"data fetch-page>extract-sections [page=1] false",
		"data split-chunks>embed-chunks [chunk=2] false",
		"order embed-chunks>upsert-vectors [] false",
		"order upsert-vectors>write-manifest [] false",
	})

	edge := harness.Find(t, graph.Edges, "edge into embed-chunks", func(e runGraphEdge) bool { return e.To == "embed-chunks" })
	items := harness.OK[runItems](t, harness.Get(t, g.s, cred, api+"/items?edge="+url.QueryEscape(edge.ID)))
	harness.Equal(t, "items of the edge", items.refs(), []string{"c1", "c2"})
	harness.Equal(t, "truncated", items.Truncated, false)
	harness.Equal(t, "kinds", items.Kinds, []harness.KindCount{{Kind: "chunk", Count: 3}, {Kind: "page", Count: 1}, {Kind: "record", Count: 1}, {Kind: "section", Count: 2}})
	records := harness.OK[runItems](t, harness.Get(t, g.s, cred, api+"/items?kind=record"))
	harness.Equal(t, "records", itemLines(records.Items), []string{"kv:citix/idx:u1 produced=upsert-vectors consumed="})
	first := harness.OK[runItems](t, harness.Get(t, g.s, cred, api+"/items?kind=chunk&limit=2"))
	harness.Equal(t, "first page", first.refs(), []string{"c1", "c2"})
	second := harness.OK[runItems](t, harness.Get(t, g.s, cred, api+"/items?kind=chunk&limit=2&cursor="+url.QueryEscape(harness.Deref(t, first.NextCursor, "nextCursor"))))
	harness.Equal(t, "second page", second.refs(), []string{"c3"})
	harness.Equal(t, "cursor of the last page", second.NextCursor, (*string)(nil))

	path := harness.OK[runItemPath](t, harness.Get(t, g.s, cred, api+"/items/path?kind=section&ref=s1"))
	harness.Equal(t, "path nodes", path.Nodes, []string{"embed-chunks", "extract-sections", "fetch-page", "split-chunks"})
	// c3 has no consumer (lost at split-chunks); c1 and c2 reach embed-chunks, which outputs nothing.
	var ends []string
	for _, e := range path.Ends {
		ends = append(ends, e.Node+":"+e.Kind)
	}
	harness.Equal(t, "path ends", ends, []string{"embed-chunks:chunk", "split-chunks:chunk"})
	harness.Equal(t, "executions", len(path.Executions), 4)
	// The record writes declare no input: no record is invented on the path of a chunk.
	for _, it := range path.Items {
		if it.Kind == "record" {
			t.Error("a record is on the path of a chunk")
		}
	}
}

// itemLines is the items as "ref produced=a,b consumed=c".
func itemLines(items []runItem) []string {
	var out []string
	for _, it := range items {
		out = append(out, fmt.Sprintf("%s produced=%s consumed=%s", it.Ref, strings.Join(it.ProducedBy, ","), strings.Join(it.ConsumedBy, ",")))
	}
	return out
}

func (g *runGraphSuite) containerEdges(t *testing.T) {
	tenant := harness.SeedTenant(t, "rt-step-graph-c")
	cred := harness.OwnerCredential(t, tenant)
	run := &harness.Pipeline{ID: "site-2", Name: "ingest-site"}
	step := func(name string, span, from, to, parent int, in, out []harness.StepArtifact) harness.OTLPSpan {
		return harness.StepSpan(harness.StepOptions{Name: name, Trace: 2, Span: span, Parent: parent, From: from, To: to, Pipeline: run, Inputs: in, Outputs: out})
	}
	harness.IngestSpans(t, g.s, tenant,
		step("read-sitemap", 1, 0, 100, 0, nil, artifactsOf("page", "p1")),
		step("ingest-page", 2, 200, 900, 0, artifactsOf("page", "p1"), nil),
		step("fetch-page", 3, 250, 300, 2, artifactsOf("page", "p1"), artifactsOf("section", "s1")),
		step("split-chunks", 4, 350, 380, 2, artifactsOf("section", "s1"), artifactsOf("chunk", "c1")),
		step("dedupe-chunks", 5, 400, 500, 2, artifactsOf("chunk", "c1"), artifactsOf("chunk", "c1")),
	)
	api := tenant.API() + "/pipelines/site-2"
	graph := harness.OK[runGraph](t, harness.Get(t, g.s, cred, api+"/graph"))
	var data []string
	for _, e := range graph.Edges {
		if e.Kind == "data" {
			data = append(data, fmt.Sprintf("%s>%s %t", e.From, e.To, e.Container))
		}
	}
	harness.Equal(t, "data edges", data, []string{
		"fetch-page>split-chunks false", "read-sitemap>fetch-page false", "read-sitemap>ingest-page true", "split-chunks>dedupe-chunks false",
	})
	// The item stays truthful: dedupe-chunks both takes and outputs c1.
	items := harness.OK[runItems](t, harness.Get(t, g.s, cred, api+"/items?kind=chunk"))
	harness.Equal(t, "items", itemLines(items.Items), []string{"c1 produced=dedupe-chunks,split-chunks consumed=dedupe-chunks"})
}

func (g *runGraphSuite) notFound(t *testing.T) {
	mine := harness.SeedTenant(t, "rt-step-graph-a")
	other := harness.SeedTenant(t, "rt-step-graph-b")
	g.seedSiteRun(t, mine)
	cookie := harness.OwnerCredential(t, mine)
	theirs := harness.OwnerCredential(t, other)
	base := func(tn harness.Tenant) string { return tn.API() + "/pipelines" }
	for _, tail := range []string{"graph", "items", "items/path?kind=page&ref=p1"} {
		harness.Equal(t, "unknown run "+tail, harness.Get(t, g.s, cookie, base(mine)+"/nope/"+tail).Status, 404)
		harness.Equal(t, "other tenant, its own environment "+tail, harness.Get(t, g.s, theirs, base(other)+"/site-1/"+tail).Status, 404)
		harness.Equal(t, "other tenant, the environment of the run "+tail, harness.Get(t, g.s, theirs, base(mine)+"/site-1/"+tail).Status, 404)
	}
	harness.Equal(t, "unknown item", harness.Get(t, g.s, cookie, base(mine)+"/site-1/items/path?kind=page&ref=zzz").Status, 404)
}

func (g *runGraphSuite) consumers(t *testing.T) {
	tenant := harness.SeedTenant(t, "pl-consumers")
	cred := harness.OwnerCredential(t, tenant)
	pl := &harness.Pipeline{ID: "consumers-1", Name: "consumers"}
	chunk := func(ids ...string) []harness.StepArtifact { return artifactsOf("chunk", ids...) }
	step := func(name string, span, from int, in, out []harness.StepArtifact) harness.OTLPSpan {
		return harness.StepSpan(harness.StepOptions{Name: name, Trace: 1, Span: span, Parent: 1, From: from, To: from + 50, Pipeline: pl, Inputs: in, Outputs: out})
	}
	harness.IngestSpans(t, g.s, tenant,
		harness.StepSpan(harness.StepOptions{Name: "root", Trace: 1, Span: 1, From: 0, To: 9000, Pipeline: pl}),
		step("split", 2, 100, nil, chunk("c1", "c2", "c3")),
		// One span takes two of the items; another takes only the first; a third only c3.
		step("embed", 3, 300, chunk("c1", "c2"), nil),
		step("audit", 4, 400, chunk("c1"), nil),
		step("archive", 5, 500, chunk("c3"), nil),
	)
	env := tenant.API()
	// The page asks for c1 and c2 only.
	path := env + "/pipelines/" + pl.ID + "/items?kind=chunk&limit=2"
	resp := harness.Get(t, g.s, cred, path)
	page := harness.OK[runItems](t, resp)
	harness.Equal(t, "truncated", page.Truncated, false)
	consumers := map[string][]string{}
	for _, it := range page.Items {
		consumers[it.Ref] = slices.Sorted(slices.Values(it.ConsumedBy))
	}
	harness.Equal(t, "consumers", consumers, map[string][]string{"c1": {"audit", "embed"}, "c2": {"embed"}})
	// Deterministic: the same read returns the same answer.
	harness.Equal(t, "the same read", string(harness.Get(t, g.s, cred, path).Body), string(resp.Body))

	// Forward provenance of each of the two items reaches the one span that took both.
	for _, c := range []struct {
		ref   string
		steps []string
	}{{"c1", []string{"audit", "embed"}}, {"c2", []string{"embed"}}} {
		graph := provenance(t, g.s, cred, tenant, "start=artifact&kind=chunk&ref="+c.ref+"&direction=forward")
		harness.Equal(t, c.ref+": steps", graph.stepNames(), c.steps)
		embed := harness.Find(t, graph.nodesOf("step"), c.ref+" embed span", func(n provNode) bool { return n.Name == "embed" })
		harness.Equal(t, c.ref+": embed span", embed.SpanID, harness.SpanOf(3))
		harness.Equal(t, c.ref+": hops cut", graph.Bounds.HopsCut, false)
		harness.Equal(t, c.ref+": nodes cut", graph.Bounds.NodesCut, 0)
	}
}
