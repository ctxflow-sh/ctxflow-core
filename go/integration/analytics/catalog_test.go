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
