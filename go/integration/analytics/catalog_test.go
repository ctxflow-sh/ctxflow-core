//go:build integration

package analytics

import (
	"net/http"
	"net/url"
	"slices"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// seedCatalog sends, through the OTLP ingest, a catalog with known counters: documents doc://a (a1, a2), doc://b (b1) and
// the chunk x1 of no source.
func seedCatalog(t *testing.T, s *harness.Server, label string) harness.Tenant {
	t.Helper()
	tenant := harness.SeedTenant(t, label)
	a := func(id string) [2]string { return [2]string{id, "doc://a"} }
	b := func(id string) [2]string { return [2]string{id, "doc://b"} }
	now := time.Now()
	for _, body := range []map[string]any{
		// T1: one retrieval returns a1, a2, b1; a second one in the same turn returns a1 again.
		harness.ChunkTurnRequest(1, now, [][2]string{a("a1"), a("a2"), b("b1")}, [][2]string{a("a1")}),
		// T2: a1 and b1.
		harness.ChunkTurnRequest(2, now, [][2]string{a("a1"), b("b1")}),
		// T3: a1 and an item with no source.
		harness.ChunkTurnRequest(3, now, [][2]string{a("a1"), {"x1", ""}}),
	} {
		harness.IngestOK(t, s, tenant.Secret, body)
	}
	return tenant
}

// counted is the counters of a document or a chunk.
type counted struct {
	Retrieved int `json:"retrieved"`
	Turns     int `json:"turns"`
}

// documentRow is a document of the catalog and chunkRow a chunk of one, as these tests read them.
type (
	documentRow struct {
		SourceID *string `json:"sourceId"`
		Chunks   int     `json:"chunks"`
		counted
	}
	chunkRow struct {
		ItemRef string `json:"itemRef"`
		counted
	}
	documentsPage struct {
		harness.Page[documentRow]
		Coverage struct {
			Retrieved     int `json:"retrieved"`
			WithoutSource int `json:"withoutSource"`
		} `json:"coverage"`
	}
)

type catalogSuite struct {
	s      *harness.Server
	seed   harness.Tenant
	other  harness.Tenant
	cookie harness.Credential
}

func TestCatalogEndpoints(t *testing.T) {
	t.Parallel()
	c := &catalogSuite{s: harness.StartServer(t)}
	c.seed = seedCatalog(t, c.s, "catalog")
	c.cookie = harness.OwnerCredential(t, c.seed)
	// A second tenant with a catalog of its own: its project must stay invisible to the first.
	c.other = seedCatalog(t, c.s, "catalog-other")
	t.Run("answers 404 for the catalog of the project of another org, and never counts its items", c.foreignProject)
	t.Run("counts retrieved per document", c.documentCounts)
	t.Run("counts retrieved per chunk", c.chunkCounts)
	t.Run("counts per chunk the turns in which a step declared it left it out, and the step that did so most", c.filteredChunks)
	t.Run("pages documents with a cursor: every row once, no duplicates", c.pagesDocuments)
	t.Run("pages chunks with a cursor: every row once, no duplicates", c.pagesChunks)
}

func (c *catalogSuite) documentsPath(query string) string {
	return "/api/v1/projects/" + c.seed.ProjectID + "/catalog/documents" + query
}

func (c *catalogSuite) chunksPath(query string) string {
	return "/api/v1/projects/" + c.seed.ProjectID + "/catalog/chunks?" + query
}

// readAll reads every page of the route with limit=1 and returns the items in order.
func readAll[T any](t *testing.T, s *harness.Server, cred harness.Credential, route func(query string) string) []T {
	t.Helper()
	var items []T
	cursor := ""
	for range 20 {
		query := "limit=1"
		if cursor != "" {
			query += "&cursor=" + url.QueryEscape(cursor)
		}
		p := harness.GetJSON[harness.Page[T]](t, s, cred, route(query))
		if len(p.Items) > 1 {
			t.Fatalf("a page of %d items with limit=1", len(p.Items))
		}
		items = append(items, p.Items...)
		if p.NextCursor == nil {
			return items
		}
		cursor = *p.NextCursor
	}
	t.Fatal("pagination did not end")
	return nil
}

func (c *catalogSuite) foreignProject(t *testing.T) {
	base := "/api/v1/projects/" + c.other.ProjectID + "/catalog"
	for _, path := range []string{
		base + "/documents", base + "/chunks?unknownSource=true", base + "/chunks?source=anything",
		c.documentsPath("?environment=" + c.other.EnvironmentID),
	} {
		if r := harness.Get(t, c.s, c.cookie, path); r.Status != http.StatusNotFound {
			t.Errorf("GET %s -> %d, want 404: %s", path, r.Status, r.Body)
		}
	}
	// The other tenant has the same item ids and sources: the counters of this one do not change.
	own := harness.GetJSON[documentsPage](t, c.s, c.cookie, c.documentsPath(""))
	harness.Equal(t, "coverage", [2]int{own.Coverage.Retrieved, own.Coverage.WithoutSource}, [2]int{7, 1})
}

func (c *catalogSuite) documentCounts(t *testing.T) {
	res := harness.GetJSON[documentsPage](t, c.s, c.cookie, c.documentsPath(""))
	if res.NextCursor != nil {
		t.Errorf("nextCursor %q, want none", *res.NextCursor)
	}
	harness.Equal(t, "coverage", [2]int{res.Coverage.Retrieved, res.Coverage.WithoutSource}, [2]int{7, 1})
	harness.Equal(t, "documents", res.Items, []documentRow{
		{SourceID: new("doc://a"), Chunks: 2, Retrieved: 4, Turns: 3},
		{SourceID: new("doc://b"), Chunks: 1, Retrieved: 2, Turns: 2},
		{SourceID: nil, Chunks: 1, Retrieved: 1, Turns: 1},
	})
}

func (c *catalogSuite) chunkCounts(t *testing.T) {
	for _, want := range []struct {
		query  string
		chunks []chunkRow
	}{
		{"source=doc%3A%2F%2Fa", []chunkRow{{"a1", counted{3, 3}}, {"a2", counted{1, 1}}}},
		{"source=doc%3A%2F%2Fb", []chunkRow{{"b1", counted{2, 2}}}},
		{"unknownSource=true", []chunkRow{{"x1", counted{1, 1}}}},
	} {
		got := harness.GetJSON[harness.Page[chunkRow]](t, c.s, c.cookie, c.chunksPath(want.query))
		harness.Equal(t, "chunks of "+want.query, got.Items, want.chunks)
	}
}

// sourceKeys lists the sources of the documents, "(none)" for the document of no source.
func sourceKeys(documents []documentRow) []string {
	return harness.Pluck(documents, func(d documentRow) string {
		if d.SourceID == nil {
			return "(none)"
		}
		return *d.SourceID
	})
}

func (c *catalogSuite) pagesDocuments(t *testing.T) {
	whole := harness.GetJSON[documentsPage](t, c.s, c.cookie, c.documentsPath(""))
	paged := readAll[documentRow](t, c.s, c.cookie, func(q string) string { return c.documentsPath("?" + q) })
	if len(paged) != 3 {
		t.Fatalf("%d documents, want 3: %+v", len(paged), paged)
	}
	keys, wholeKeys := sourceKeys(paged), sourceKeys(whole.Items)
	if got := len(slices.Compact(slices.Sorted(slices.Values(keys)))); got != len(keys) {
		t.Errorf("%d distinct documents among %d rows: %v", got, len(keys), keys)
	}
	harness.Equal(t, "documents", keys, wholeKeys)
}

func (c *catalogSuite) pagesChunks(t *testing.T) {
	paged := readAll[chunkRow](t, c.s, c.cookie, func(q string) string { return c.chunksPath(q + "&source=doc%3A%2F%2Fa") })
	harness.Equal(t, "chunks", harness.Pluck(paged, func(c chunkRow) string { return c.ItemRef }), []string{"a1", "a2"})
}

// filteredRow is a chunk of the catalog as the filtered-out figures read it.
type filteredRow struct {
	ItemRef          string  `json:"itemRef"`
	Retrieved        int     `json:"retrieved"`
	FilteredOut      int     `json:"filteredOut"`
	FilteredMostlyBy *string `json:"filteredMostlyBy"`
}

// chunkFigures are the figures of a chunk; by is "null" when no step is named.
type chunkFigures struct {
	retrieved, filteredOut int
	by                     string
}

// searchesIn is a retrieval of the chunks, each declaring the document (none when empty). The text hash of a chunk
// repeats its id without the first letter.
func searchesIn(document string, ids ...string) spanMaker {
	return func(o harness.SpanOptions) harness.OTLPSpan {
		if document != "" {
			metadata := harness.Pluck(ids, func(string) string { return sourceOf(document) })
			o.Attributes = []harness.KeyValue{harness.StringList("ctxflow.retrieval.item_metadata", metadata)}
		}
		hashes := harness.Pluck(ids, func(id string) string { return harness.HexHash(id[1:]) })
		return harness.RetrievalSpan("search", o, ids, hashes)
	}
}

// searches is a retrieval of the chunks of doc://f.
func searches(ids ...string) spanMaker { return searchesIn("doc://f", ids...) }

// chooses is a step of the name that declares it received input and passed on kept (none when empty).
func chooses(name string, input []string, kept ...string) spanMaker {
	return stepThatChose(true, harness.Selection{Kind: "select", Name: name, Input: input, Kept: append([]string{}, kept...)})
}

// undeclaredSteps are the steps that do not declare a discard of f4: a reranker that does not say what it received, a
// select that does not say what it kept, a failed step and an incomplete list (it kept what it did not receive).
func undeclaredSteps() []spanMaker {
	return []spanMaker{
		stepThatChose(true, harness.Selection{Kind: "rerank", Name: "silent", Kept: []string{"f3"}}),
		stepThatChose(true, harness.Selection{Kind: "select", Name: "unsaid", Input: []string{"f4", "f3"}}),
		func(o harness.SpanOptions) harness.OTLPSpan {
			o.Failed = true
			return harness.SelectionSpan(o, harness.Selection{
				Kind: "select", Name: "broken", Status: "ERROR", Input: []string{"f4"}, Kept: []string{},
			})
		},
		chooses("incomplete", []string{"f4", "f3"}, "f3", "stranger"),
	}
}

// turnAt is the turn n that starts at the instant.
func turnAt(n int, at time.Time, calls ...spanMaker) map[string]any {
	return turnBody(n, at.UTC().Format(time.RFC3339Nano), calls...)
}

// filteredTraffic is the turns of the environment, from the instant on. The second turn is sent twice; in its newest version the step "gamma"
// keeps f5 and leaves out f6, the other way round than in the first. No search of the third turn returns f7, and the
// seventh turn has no search.
func filteredTraffic(from time.Time) []map[string]any {
	gamma := func(kept string) spanMaker { return chooses("gamma", []string{"f5", "f6"}, kept) }
	second := func(kept string) map[string]any {
		return turnAt(2, from.Add(time.Millisecond), searches("f1", "f5", "f6"), chooses("yak", []string{"f1"}), gamma(kept))
	}
	reranker := func(o harness.SpanOptions) harness.OTLPSpan {
		doc := func(id string) harness.RerankedDocument { return harness.RerankedDocument{ID: id, Score: 0.5} }
		return harness.RerankerSpan(o, "RankerOI._postprocess_nodes",
			[]harness.RerankedDocument{doc("f8"), doc("f9")}, []harness.RerankedDocument{doc("f9")})
	}
	// T1: "zeta" runs three times; "beta", then "alpha", leave out f2.
	first := append([]spanMaker{
		searches("f1", "f2", "f3", "f4", "f5", "f6", "f7"),
		chooses("zeta", []string{"f1"}), chooses("zeta", []string{"f1"}), chooses("zeta", []string{"f1"}),
		chooses("beta", []string{"f2"}), chooses("alpha", []string{"f2"}),
	}, undeclaredSteps()...)
	return []map[string]any{
		turnAt(1, from, first...),
		second("f6"),
		second("f5"),
		turnAt(3, from.Add(2*time.Millisecond), searches("f1", "f8", "f9"), chooses("yak", []string{"f1", "f7"}), reranker),
		turnAt(7, from.Add(3*time.Millisecond), chooses("unsearched", []string{"f2", "f7"})),
	}
}

// documentTraffic is the chunk m1 in two documents, each turn dropping it with no metadata or not at all; a chunk of no
// source that the step places in a document; and a chunk that the step knows only by its text hash.
func documentTraffic(from time.Time) []map[string]any {
	placed := stepThatChose(true, harness.Selection{
		Kind: "select", Name: "placed", Input: []string{"u1"}, InputMetadata: []string{sourceOf("doc://f")}, Kept: []string{},
	})
	byHash := stepThatChose(true, harness.Selection{
		Kind: "select", Name: "by-hash", Input: []string{""}, InputHashes: []string{harness.HexHash("c")}, Kept: []string{},
	})
	return []map[string]any{
		turnAt(8, from, searches("m1"), chooses("in-f", []string{"m1"})),
		turnAt(9, from, searchesIn("doc://g", "m1"), chooses("in-g", []string{"m1"})),
		turnAt(10, from, searchesIn("doc://g", "m1")),
		turnAt(11, from, searchesIn("", "u1"), placed),
		turnAt(12, from, searches("hc"), byHash),
	}
}

// The sources the chunks are listed by.
const (
	inDocF    = "source=doc%3A%2F%2Ff"
	inDocG    = "source=doc%3A%2F%2Fg"
	inUnknown = "unknownSource=true"
)

// figures reads the chunks of a source of the project with the extra query, by item ref.
func (c *catalogSuite) figures(
	t *testing.T, project harness.Tenant, cred harness.Credential, source, query string,
) map[string]chunkFigures {
	t.Helper()
	path := "/api/v1/projects/" + project.ProjectID + "/catalog/chunks?" + source + query
	page := harness.OK[harness.Page[filteredRow]](t, harness.Get(t, c.s, cred, path))
	out := map[string]chunkFigures{}
	for _, r := range page.Items {
		out[r.ItemRef] = chunkFigures{r.Retrieved, r.FilteredOut, harness.TextOr(r.FilteredMostlyBy, "null")}
	}
	return out
}

func (c *catalogSuite) filteredChunks(t *testing.T) {
	tenant := harness.SeedTenant(t, "catalog-filtered")
	cred := harness.OwnerCredential(t, tenant)
	outside := func(n int, at time.Time) map[string]any {
		return turnAt(n, at, searches("f3"), chooses("outside", []string{"f3"}))
	}
	// What must not count in the range: f3 left out 20 days ago, sent before the range starts.
	harness.IngestOK(t, c.s, tenant.Secret, outside(4, time.Now().AddDate(0, 0, -20)))
	time.Sleep(50 * time.Millisecond)
	start := time.Now()
	time.Sleep(50 * time.Millisecond)
	now := time.Now()
	harness.IngestAll(t, c.s, tenant.Secret, filteredTraffic(now)...)
	harness.IngestAll(t, c.s, tenant.Secret, documentTraffic(now)...)
	// Nor in another environment or another organization.
	second := harness.SeedEnvironment(t, tenant, "second")
	harness.IngestOK(t, c.s, second.Secret, outside(5, now))
	foreign := harness.SeedTenant(t, "catalog-filtered-foreign")
	harness.IngestOK(t, c.s, foreign.Secret, outside(6, now))

	own := "&environment=" + tenant.EnvironmentID
	inRange := "&from=" + harness.ISOText(start) + "&to=2100-01-01T00:00:00Z"
	want := map[string]chunkFigures{
		// T1, T2, T3; "yak" in two turns beats "zeta" in one, however many calls.
		"f1": {3, 3, "yak"},
		// Two steps in one turn: one turn, and the tie goes to the first name. The turn with no search adds nothing.
		"f2": {1, 1, "alpha"},
		"f3": {1, 0, "null"},
		"f4": {1, 0, "null"},
		"f5": {2, 0, "null"},
		"f6": {2, 1, "gamma"},
		// Declared in turns where no search returned it: neither column counts them.
		"f7": {1, 0, "null"},
		"f8": {1, 1, "RankerOI"},
		"f9": {1, 0, "null"},
		// Its own document only: the drop of the other document's turn does not count here.
		"m1": {1, 1, "in-f"},
		// Known by the step only by its text hash.
		"hc": {1, 1, "by-hash"},
	}
	harness.Equal(t, "chunks of doc://f in the range", c.figures(t, tenant, cred, inDocF, own+inRange), want)
	harness.Equal(t, "chunks of doc://g in the range", c.figures(t, tenant, cred, inDocG, own+inRange),
		map[string]chunkFigures{"m1": {2, 1, "in-g"}})
	// The search declared no source: the discard counts there, whatever document the step declares.
	harness.Equal(t, "u1 with no source", c.figures(t, tenant, cred, inUnknown, own+inRange)["u1"], chunkFigures{1, 1, "placed"})
	// The drops left out above do exist where they belong.
	harness.Equal(t, "f3 without a range", c.figures(t, tenant, cred, inDocF, own)["f3"], chunkFigures{2, 1, "outside"})
	harness.Equal(t, "f3 in the other environment",
		c.figures(t, tenant, cred, inDocF, "&environment="+second.EnvironmentID+inRange)["f3"], chunkFigures{1, 1, "outside"})
}
