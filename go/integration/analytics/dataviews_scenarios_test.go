//go:build integration

package analytics

import (
	"encoding/json"
	"net/url"
	"slices"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// retrievalIDsUnlock is the reason a figure gives while retrieval ids are not received, and retrievalGuide the guide
// that explains how to send them.
const (
	retrievalIDsUnlock = "Retrieval with IDs: Retriever spans with document.id and score"
	retrievalGuide     = "https://docs.ctxflow.sh/instrument/retrieval/#a-complete-rag-turn"
)

// neverPage is the page of GET .../data/never-retrieved: documents or chunks, by level.
type neverPage struct {
	Level      string          `json:"level"`
	Items      json.RawMessage `json:"items"`
	NextCursor *string         `json:"nextCursor"`
}

// neverContent is the figure of GET .../data/never-retrieved.
type neverContent struct {
	Guard struct {
		Complete bool `json:"complete"`
	} `json:"guard"`
	Total ratioFigure `json:"total"`
	Page  neverPage   `json:"page"`
}

// neverBody is GET .../data/never-retrieved.
type neverBody struct {
	EnvironmentID string                 `json:"environmentId"`
	Range         viewRange              `json:"range"`
	Result        figureOf[neverContent] `json:"result"`
}

// neverChunk is a chunk of the chunk level of the never retrieved view.
type neverChunk struct {
	ChunkID      string `json:"chunkId"`
	InIndexSince string `json:"inIndexSince"`
}

// pageItems decodes the items of a never retrieved page; the test fails when the level is not the expected one.
func pageItems[T any](t *testing.T, p neverPage, level string) []T {
	t.Helper()
	if p.Level != level {
		t.Fatalf("page level %q, want %q", p.Level, level)
	}
	var items []T
	harness.DecodeJSON(t, string(p.Items), &items)
	return items
}

// resultOf is the content of the result of a never retrieved view; the test fails when it has no value.
func resultOf(t *testing.T, v neverBody) neverContent {
	t.Helper()
	return harness.Deref(t, v.Result.Value, "result value")
}

// viewsOverScenarios is the read scenarios (chunks and index events, records) read as a viewer.
type viewsOverScenarios struct {
	s                      *harness.Server
	w                      *harness.World
	chunks, records, empty dataAccount
}

func TestDataViewsOverReadScenarios(t *testing.T) {
	t.Parallel()
	v := &viewsOverScenarios{s: harness.StartServer(t)}
	v.w = harness.SeedWorld(t, v.s)
	viewer := v.w.A.As(harness.RoleViewer)
	v.chunks = dataAccount{v.w.A.Tenant, viewer}
	v.records = dataAccount{harness.SeedEnvironment(t, v.w.A.Tenant, "records"), viewer}
	v.empty = dataAccount{harness.SeedEnvironment(t, v.w.A.Tenant, "empty"), viewer}
	// every span of these scenarios exists twice: a wrong first version, then the final one
	harness.IngestIndexScenario(t, v.s, v.chunks.tenant)
	harness.IngestRecordScenario(t, v.s, v.records.tenant)

	t.Run("delivered", v.delivered)
	t.Run("never retrieved over an index with chunks no turn retrieved", func(t *testing.T) {
		t.Run("lists by document the live chunks that no agent retrieved, with the guard that the ids match", v.neverByDocument)
		t.Run("lists the chunks and pages them with a cursor", v.neverChunks)
		t.Run("is unavailable in an environment with no index", v.neverWithoutIndex)
	})
	t.Run("index health and sources over the observer events", func(t *testing.T) {
		t.Run("measures the declared source coverage and the changes per day of the index", v.indexCoverage)
		t.Run("lists the sources, deleted-still-indexed and index-behind first, then the latest change first", v.sourcesOrder)
	})
	t.Run("records", func(t *testing.T) {
		t.Run("counts distinct records read and written per data source on the latest versions, most records first", v.recordCounts)
		t.Run("keeps the activity of the window only", v.recordWindows)
		t.Run("pages with a cursor: one source per page, none repeated", v.recordPages)
		t.Run("is empty for an environment with no records", v.recordsEmpty)
	})
	t.Run("record versions", func(t *testing.T) {
		t.Run("lists the records one by one: latest activity first, then the source id", v.versionsOrder)
		t.Run("filters by source and by window", v.versionsFilters)
		t.Run("pages through every record with a cursor: none skipped, none repeated", v.versionsPages)
		t.Run("is empty in an environment with no records", v.versionsEmpty)
	})
}

// deliveredBody is GET .../data/delivered.
type deliveredBody struct {
	EnvironmentID string `json:"environmentId"`
	Range         window `json:"range"`
	Result        figureOf[struct {
		Chunks int `json:"chunks"`
		Turns  int `json:"turns"`
	}] `json:"result"`
}

func (v *viewsOverScenarios) delivered(t *testing.T) {
	t.Run("counts distinct (turn, item) pairs on the latest version of each span, buckets the turns and ranks documents", func(t *testing.T) {
		before := harness.SnapshotTenant(t, v.w.A.Tenant.TenantID)
		out, doc := readData[deliveredBody](t, v.s, v.chunks, "delivered", harness.RangeAll.Query())
		harness.Equal(t, "environmentId", out.EnvironmentID, v.chunks.tenant.EnvironmentID)
		harness.Equal(t, "range", out.Range, window(harness.RangeAll))
		harness.Equal(t, "status", out.Result.Status, "available")
		// T1 a1 a2 b1 (a1 twice, and the first version of the retrieval named zz1..zz3), T2 a1 b1, T3 a1 x1, T4 none.
		harness.AssertJSONEqual(t, "result value", harness.JSONAt(t, doc, "result", "value"), `{
			"chunks": 7, "turns": 4, "perTurn": 1.75,
			"distribution": [{"label":"0","turns":1},{"label":"1","turns":0},{"label":"2-3","turns":3},{"label":"4-6","turns":0},{"label":"7+","turns":0}],
			"topDocuments": [
				{"sourceId":"doc://a","sourceTitle":null,"delivered":4,"turns":3},
				{"sourceId":"doc://b","sourceTitle":null,"delivered":2,"turns":2}]}`)
		harness.AssertUnchanged(t, v.w.A.Tenant.TenantID, before)
	})
	t.Run("leaves out what a step declared it discarded, unless a later span returned it again", v.deliveredAfterSelection)
	for _, c := range []struct {
		name          string
		rng           harness.DayRange
		chunks, turns int
	}{{"day 1", harness.RangeD1, 7, 3}, {"day 2", harness.RangeD2, 0, 1}} {
		t.Run("keeps the turns of "+c.name+" only", func(t *testing.T) {
			out, _ := readData[deliveredBody](t, v.s, v.chunks, "delivered", c.rng.Query())
			value := harness.Deref(t, out.Result.Value, "result value")
			harness.Equal(t, "chunks and turns", [2]int{value.Chunks, value.Turns}, [2]int{c.chunks, c.turns})
		})
	}
	t.Run("has no turn and no per-turn figure in a window with no data", func(t *testing.T) {
		_, doc := readData[deliveredBody](t, v.s, v.chunks, "delivered", harness.RangeNone.Query())
		value := harness.JSONAt(t, doc, "result", "value")
		harness.AssertJSONMatches(t, "result value", value, `{"chunks":0,"turns":0,"perTurn":null,"topDocuments":[]}`)
	})
	t.Run("says unavailable, with the signal that unlocks it and no value, in an environment without retrievals", func(t *testing.T) {
		out, _ := readData[deliveredBody](t, v.s, v.empty, "delivered", harness.RangeAll.Query())
		assertUnavailable(t, "result", out.Result, "")
		harness.Equal(t, "unlockedBy", out.Result.UnlockedBy, new(retrievalIDsUnlock))
		harness.Equal(t, "docsPath", out.Result.DocsPath, new(retrievalGuide))
	})
}

// deliveredAfterSelection reads an environment of its own: a turn with a step that keeps a1 of a1 a2 a3 and a later
// search that returns a3 again, a turn without steps, and a turn of two rounds of search and rerank. The steps pass on
// ids only: an item is one per turn, whichever span gives its source.
func (v *viewsOverScenarios) deliveredAfterSelection(t *testing.T) {
	a := dataAccount{harness.SeedEnvironment(t, v.w.A.Tenant, "selected"), v.chunks.cred}
	search := func(ids ...string) spanMaker {
		return func(o harness.SpanOptions) harness.OTLPSpan {
			metadata := harness.Pluck(ids, func(string) string { return sourceOf("doc://a") })
			o.Attributes = []harness.KeyValue{harness.StringList("ctxflow.retrieval.item_metadata", metadata)}
			return harness.RetrievalSpan("search", o, ids, harness.Pluck(ids, func(id string) string { return harness.HexHash(id[1:]) }))
		}
	}
	step := func(kind string, input []string, kept ...string) spanMaker {
		return stepThatChose(true, harness.Selection{Kind: kind, Input: input, Kept: kept})
	}
	harness.IngestAll(t, v.s, a.tenant.Secret,
		turnBody(1, "09:00:00", search("a1", "a2", "a3"), step("select", []string{"a1", "a2", "a3"}, "a1"), search("a3")),
		turnBody(2, "09:10:00", search("a1", "a2")),
		turnBody(3, "09:20:00",
			search("a1", "a2"), step("rerank", []string{"a1", "a2"}, "a1"),
			search("a1", "a2", "a3", "a4"), step("rerank", []string{"a1", "a2", "a3", "a4"}, "a4")))

	_, doc := readData[deliveredBody](t, v.s, a, "delivered", selectionMonth)
	// Turn 1 delivers a1 and a3, turn 2 a1 and a2, turn 3 a1 (from its first round) and a4.
	harness.AssertJSONEqual(t, "result value", harness.JSONAt(t, doc, "result", "value"), `{
		"chunks": 6, "turns": 3, "perTurn": 2,
		"distribution": [{"label":"0","turns":0},{"label":"1","turns":0},{"label":"2-3","turns":3},{"label":"4-6","turns":0},{"label":"7+","turns":0}],
		"topDocuments": [{"sourceId":"doc://a","sourceTitle":null,"delivered":6,"turns":3}]}`)
	var ofTurns []int
	for n := 1; n <= 3; n++ {
		path := a.tenant.API() + "/turns/" + harness.TraceOf(n) + "-" + harness.SpanOf(n*10)
		ofTurns = append(ofTurns, harness.OK[turnDelivery](t, harness.Get(t, v.s, a.cred, path)).DeliveredItems)
	}
	harness.Equal(t, "deliveredItems of getTurn", ofTurns, []int{2, 2, 2})
}

func (v *viewsOverScenarios) neverByDocument(t *testing.T) {
	out, doc := readData[neverBody](t, v.s, v.chunks, "never-retrieved", harness.RangeAll.Query())
	harness.Equal(t, "status", out.Result.Status, "available")
	// 6 live chunks (a1 a2 a3 b1 d1 x1); the turns retrieved a1 a2 b1 x1.
	harness.AssertJSONEqual(t, "guard", harness.JSONAt(t, doc, "result", "value", "guard"),
		`{"matchRate":`+ratioText(4, 4)+`,"retrievalIdCoverage":`+ratioText(4, 4)+`,"complete":true}`)
	content := resultOf(t, out)
	harness.Equal(t, "level", content.Page.Level, "documents")
	// a document that a retrieved item declares by source_id is retrieved and is not listed: doc://a (a1 a2 retrieved,
	// a3 not) is out, doc://d is listed whole
	harness.AssertJSONEqual(t, "items", harness.JSONAt(t, doc, "result", "value", "page", "items"), `[{
		"sourceId":"doc://d","sourceTitle":null,"indexCount":1,"liveChunks":1,"neverRetrievedChunks":1,"fullyNeverRetrieved":true,
		"inIndexSince":"2026-11-20T08:30:00.000Z"}]`)
	if content.Page.NextCursor != nil {
		t.Errorf("nextCursor %q, want none", *content.Page.NextCursor)
	}
}

func (v *viewsOverScenarios) neverChunks(t *testing.T) {
	query := harness.RangeAll.Query() + "&level=chunks&limit=1"
	first, firstDoc := readData[neverBody](t, v.s, v.chunks, "never-retrieved", query)
	cursor := harness.Deref(t, resultOf(t, first).Page.NextCursor, "nextCursor of the first page")
	second, _ := readData[neverBody](t, v.s, v.chunks, "never-retrieved", query+"&cursor="+url.QueryEscape(cursor))
	var ids []string
	for _, page := range []neverBody{first, second} {
		ids = append(ids, harness.Pluck(pageItems[neverChunk](t, resultOf(t, page).Page, "chunks"), func(c neverChunk) string { return c.ChunkID })...)
	}
	slices.Sort(ids)
	harness.Equal(t, "chunk ids", ids, []string{"a3", "d1"})
	// never retrieved live chunks over live chunks: a3 and d1 of 6
	harness.AssertJSONEqual(t, "total", harness.JSONAt(t, firstDoc, "result", "value", "total"), ratioText(2, 6))
	if resultOf(t, second).Page.NextCursor != nil {
		t.Error("the second page has a nextCursor")
	}
}

func (v *viewsOverScenarios) neverWithoutIndex(t *testing.T) {
	out, _ := readData[neverBody](t, v.s, v.empty, "never-retrieved", harness.RangeAll.Query())
	assertUnavailable(t, "result", out.Result, "")
}

func (v *viewsOverScenarios) indexCoverage(t *testing.T) {
	out, doc := readData[indexHealthBody](t, v.s, v.chunks, "index-health", harness.RangeAll.Query())
	if len(out.Coverage.Indexes) != 1 {
		t.Fatalf("%d indexes, want 1: %+v", len(out.Coverage.Indexes), out.Coverage.Indexes)
	}
	harness.Equal(t, "index", [2]any{out.Coverage.Indexes[0].IndexName, out.Coverage.Indexes[0].LiveChunks}, [2]any{"kb-main", 6})
	// five of the six chunks declare source_id and source_version (x1 declares none)
	harness.AssertJSONEqual(t, "coverage total", harness.JSONAt(t, doc, "coverage", "total", "value"), ratioText(5, 6))
	daily := harness.Deref(t, out.Daily.Value, "daily series")
	harness.Equal(t, "changes", daily.Total, 6)
	day := harness.Find(t, daily.Days, "the first day", func(d map[string]any) bool { return d["day"] == "2026-11-20" })
	harness.AssertJSONEqual(t, "first day", day, `{"day":"2026-11-20","inserts":6,"updates":0,"deletes":0,"total":6,"baselines":0}`)
}

func (v *viewsOverScenarios) sourcesOrder(t *testing.T) {
	out, _ := readData[sourcesBody](t, v.s, v.chunks, "sources", harness.RangeAll.Query())
	// a source read of an ingestion is always an update (it reads on every run)
	type source struct {
		Name, ID string
		Version  *string
		Op, At   string
	}
	harness.Equal(t, "sources", harness.Pluck(out.Items, func(r sourceRow) source { return source{r.SourceName, r.SourceID, r.Version, r.Op, r.LastChangedAt} }), []source{
		{"kb-git", "doc://d", new("v1"), "update", "2026-11-20T08:20:00.000000Z"},
		{"kb-git", "doc://b", new("v1"), "update", "2026-11-20T08:10:00.000000Z"},
		{"kb-git", "doc://a", new("v1"), "update", "2026-11-20T08:00:00.000000Z"},
	})
	harness.Equal(t, "liveChunks", harness.Pluck(out.Items, func(r sourceRow) *int { return r.LiveChunks.Value }), []*int{new(1), new(1), new(3)})
	harness.Equal(t, "indexUpToDate", harness.Pluck(out.Items, func(r sourceRow) *bool { return r.IndexUpToDate.Value }), []*bool{new(true), new(true), new(true)})
	harness.Equal(t, "totals", [3]int{total(t, out, "observed"), total(t, out, "deletedStillIndexed"), total(t, out, "indexBehind")}, [3]int{3, 0, 0})
	if out.NextCursor != nil {
		t.Errorf("nextCursor %q, want none", *out.NextCursor)
	}
}

// recordSource is a data source of GET .../data/records.
type recordSource struct {
	DataSource string `json:"dataSource"`
	Records    int    `json:"records"`
	Written    int    `json:"written"`
}

// recordsBody is GET .../data/records.
type recordsBody struct {
	EnvironmentID string         `json:"environmentId"`
	Range         any            `json:"range"`
	Items         []recordSource `json:"items"`
	NextCursor    *string        `json:"nextCursor"`
}

// recordsRead reads GET .../data/records of the environment of the account, with every field of the body named.
func (v *viewsOverScenarios) recordsRead(t *testing.T, a dataAccount, query string) recordsBody {
	t.Helper()
	return harness.OKExact[recordsBody](t, harness.Get(t, v.s, a.cred, a.dataPath("records", query)))
}

func (v *viewsOverScenarios) recordCounts(t *testing.T) {
	before := harness.SnapshotTenant(t, v.w.A.Tenant.TenantID)
	out := v.recordsRead(t, v.records, harness.RangeAll.Query())
	harness.Equal(t, "environmentId", out.EnvironmentID, v.records.tenant.EnvironmentID)
	// the first versions named cz (a read) and cX, kX (writes): none of them is a record
	harness.Equal(t, "sources", out.Items, []recordSource{{"crm", 3, 2}, {"kv", 1, 1}})
	if out.NextCursor != nil {
		t.Errorf("nextCursor %q, want none", *out.NextCursor)
	}
	harness.AssertUnchanged(t, v.w.A.Tenant.TenantID, before)
}

func (v *viewsOverScenarios) recordWindows(t *testing.T) {
	harness.Equal(t, "day 1", v.recordsRead(t, v.records, harness.RangeD1.Query()).Items, []recordSource{{"crm", 2, 1}})
	harness.Equal(t, "day 2", v.recordsRead(t, v.records, harness.RangeD2.Query()).Items, []recordSource{{"crm", 1, 1}, {"kv", 1, 1}})
}

func (v *viewsOverScenarios) recordPages(t *testing.T) {
	query := harness.RangeAll.Query() + "&limit=1"
	names := func(b recordsBody) []string {
		return harness.Pluck(b.Items, func(i recordSource) string { return i.DataSource })
	}
	first := v.recordsRead(t, v.records, query)
	harness.Equal(t, "first page", names(first), []string{"crm"})
	cursor := harness.Deref(t, first.NextCursor, "nextCursor of the first page")
	second := v.recordsRead(t, v.records, query+"&cursor="+url.QueryEscape(cursor))
	harness.Equal(t, "second page", names(second), []string{"kv"})
	if second.NextCursor != nil {
		t.Errorf("nextCursor of the second page %q, want none", *second.NextCursor)
	}
}

func (v *viewsOverScenarios) recordsEmpty(t *testing.T) {
	empty := v.recordsRead(t, v.empty, harness.RangeAll.Query())
	harness.Equal(t, "items", empty.Items, []recordSource{})
	if empty.NextCursor != nil {
		t.Errorf("nextCursor %q, want none", *empty.NextCursor)
	}
}

// recordVersion is a record of GET .../data/record-versions.
type recordVersion struct {
	SourceID           string  `json:"sourceId"`
	Source             string  `json:"source"`
	ID                 string  `json:"id"`
	LastReadAt         *string `json:"lastReadAt"`
	Reads              int     `json:"reads"`
	LastWrittenVersion *string `json:"lastWrittenVersion"`
	LastWrittenAt      *string `json:"lastWrittenAt"`
	Writer             *string `json:"writer"`
	Writes             int     `json:"writes"`
}

// recordVersionsPage is a page of GET .../data/record-versions.
type recordVersionsPage struct {
	Window     window          `json:"window"`
	Items      []recordVersion `json:"items"`
	NextCursor *string         `json:"nextCursor"`
}

// recordOrder is the records of the scenario, latest activity first, then the source id.
var recordOrder = []string{"crm/c3", "kv/k1", "kv/k7", "crm/c9", "crm/c1", "crm/c2"}

// versions reads the record versions of the environment of the account.
func (v *viewsOverScenarios) versions(t *testing.T, a dataAccount, query string) recordVersionsPage {
	t.Helper()
	page, _ := readData[recordVersionsPage](t, v.s, a, "record-versions", query)
	return page
}

// sourceIDs lists the source ids of the records of the page.
func sourceIDs(p recordVersionsPage) []string {
	return harness.Pluck(p.Items, func(r recordVersion) string { return r.SourceID })
}

// activity is the reads and writes of a record: its last read, reads, last written version, last write, writer and writes.
type activity struct {
	ID                                string
	LastReadAt                        *string
	Reads                             int
	LastWrittenVersion, LastWrittenAt *string
	Writer                            *string
	Writes                            int
}

func (v *viewsOverScenarios) versionsOrder(t *testing.T) {
	before := harness.SnapshotTenant(t, v.w.A.Tenant.TenantID)
	out := v.versions(t, v.records, harness.RangeAll.Query())
	harness.Equal(t, "window", out.Window, window(harness.RangeAll))
	harness.Equal(t, "records", sourceIDs(out), recordOrder)
	if out.NextCursor != nil {
		t.Errorf("nextCursor %q, want none", *out.NextCursor)
	}
	harness.Equal(t, "activity", harness.Pluck(out.Items, func(r recordVersion) activity {
		return activity{r.SourceID, r.LastReadAt, r.Reads, r.LastWrittenVersion, r.LastWrittenAt, r.Writer, r.Writes}
	}), []activity{
		{"crm/c3", new("2026-11-21T10:00:00.100Z"), 1, nil, nil, nil, 0},
		{"kv/k1", new("2026-11-21T10:00:00.100Z"), 1, nil, nil, nil, 0},
		{"kv/k7", nil, 0, new("1"), new("2026-11-21T08:30:00.000Z"), new("kv-sync"), 1},
		{"crm/c9", nil, 0, new("1"), new("2026-11-21T08:00:00.000Z"), new("crm-sync"), 1},
		{"crm/c1", new("2026-11-20T09:10:00.100Z"), 2, new("2"), new("2026-11-20T12:00:00.000Z"), new("crm-sync"), 1},
		{"crm/c2", new("2026-11-20T09:00:00.100Z"), 1, nil, nil, nil, 0},
	})
	c1 := harness.Find(t, out.Items, "record crm/c1", func(r recordVersion) bool { return r.SourceID == "crm/c1" })
	harness.Equal(t, "source and id of crm/c1", [2]string{c1.Source, c1.ID}, [2]string{"crm", "c1"})
	harness.AssertUnchanged(t, v.w.A.Tenant.TenantID, before)
}

func (v *viewsOverScenarios) versionsFilters(t *testing.T) {
	harness.Equal(t, "source kv", sourceIDs(v.versions(t, v.records, harness.RangeAll.Query()+"&source=kv")), []string{"kv/k1", "kv/k7"})
	harness.Equal(t, "day 2", sourceIDs(v.versions(t, v.records, harness.RangeD2.Query())), recordOrder[:4])
	harness.Equal(t, "a day with no data", v.versions(t, v.records, harness.RangeNone.Query()).Items, []recordVersion{})
}

func (v *viewsOverScenarios) versionsPages(t *testing.T) {
	var seen []string
	pages := harness.Pages[recordVersion](t, v.s, v.records.cred, v.records.dataPath("record-versions", harness.RangeAll.Query()+"&limit=2"))
	for i, page := range pages {
		if len(page.Items) > 2 {
			t.Errorf("page %d has %d items, want at most 2", i+1, len(page.Items))
		}
		seen = append(seen, harness.Pluck(page.Items, func(r recordVersion) string { return r.SourceID })...)
	}
	harness.Equal(t, "pages", len(pages), 3)
	harness.Equal(t, "records of the pages", seen, recordOrder)
}

func (v *viewsOverScenarios) versionsEmpty(t *testing.T) {
	harness.Equal(t, "items", v.versions(t, v.empty, harness.RangeAll.Query()).Items, []recordVersion{})
}
