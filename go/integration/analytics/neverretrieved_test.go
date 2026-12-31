//go:build integration

package analytics

import (
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// The day of the events of the retrieval scenarios, and the guides the unavailable figures point to.
var (
	retrievalDay   = harness.ScenarioDay
	retrievalSince = retrievalDay + "T08:00:00.000Z"
	ingestionGuide = "https://docs.ctxflow.sh/instrument/ingestion/"
)

// retrievalFarFuture is the end of harness.Window as the API writes it.
var retrievalFarFuture = strings.TrimSuffix(harness.WindowTo, "Z") + ".000Z"

// indexChange is one chunk write or delete of an ingestion (ingest.upsert, ingest.delete): the chunk and its declared source.
type indexChange struct {
	index, chunk, op string
	// observedAt is the end of the span (RFC 3339).
	observedAt              string
	sourceID, sourceVersion string
}

// retrievalAt is a time of the day of the scenarios as an RFC 3339 text with microseconds.
func retrievalAt(clock string) string { return retrievalDay + "T" + clock + ".000000Z" }

// neverFixtures builds the OTLP requests of the retrieval scenarios; the labels of the traces come from one counter.
type neverFixtures struct{ counter int }

// indexBody is one OTLP request with an ingestion span per change: an upsert (insert, update) or a delete of one chunk.
func (n *neverFixtures) indexBody(changes []indexChange) map[string]any {
	spans := make([]harness.PipelineSpan, len(changes))
	for i, c := range changes {
		n.counter++
		name := "ingest.upsert"
		if c.op == "delete" {
			name = "ingest.delete"
		}
		spans[i] = harness.PipelineSpan{
			Name: name, Service: c.index, Trace: n.counter, Span: n.counter, At: c.observedAt, IDs: []string{c.chunk},
			SourceID: c.sourceID, SourceVersion: c.sourceVersion,
		}
	}
	return harness.PipelineBody(spans...)
}

// retrievalBody is a turn that searches and gets one scored chunk (declaring sourceID unless empty); the turn starts one
// second before the time of the day.
func (n *neverFixtures) retrievalBody(t *testing.T, chunk, clock, day, sourceID string) map[string]any {
	t.Helper()
	n.counter++
	trace := fmt.Sprintf("7%031d", n.counter)
	turn, call := "a"+trace[1:16], "b"+trace[1:16]
	identity := []harness.KeyValue{harness.Attribute("ctxflow.conversation.id", "s-"+trace), harness.Attribute("ctxflow.end_user.id", "u-1")}
	span := func(id, parent, name string, from, to int, attrs []harness.KeyValue) harness.OTLPSpan {
		return harness.WireSpan(harness.WireSpanOptions{
			TraceID: trace, SpanID: id, ParentSpanID: parent, Name: name, Kind: 1,
			Start: harness.Nano(day+"T"+clock+"Z", from), End: harness.Nano(day+"T"+clock+"Z", to), Attributes: attrs, Status: map[string]any{"code": 0},
		})
	}
	callAttrs := append(slices.Clone(identity), harness.Attribute("ctxflow.tool.name", "search"), harness.Attribute("ctxflow.tool.kind", "retrieval"),
		harness.Attribute("ctxflow.tool.status", "OK"), harness.StringList("ctxflow.retrieval.item_ids", []string{chunk}))
	if sourceID != "" {
		callAttrs = append(callAttrs, harness.StringList("ctxflow.retrieval.item_metadata", []string{harness.JSON(t, map[string]string{"ctxflow.source_id": sourceID})}))
	}
	return harness.RequestBody("golden-agent", span(turn, "", "agent.turn", -1000, 3000,
		append(slices.Clone(identity), harness.Attribute("ctxflow.agent.operation", "invoke"))), span(call, turn, "agent.tool_call", 0, 2000, callAttrs))
}

// agentOnlyBody is a turn at 10:00:00 of the day with an agent span only: no identity, no tool, no retrieval.
func (n *neverFixtures) agentOnlyBody(day string) map[string]any {
	n.counter++
	id := fmt.Sprintf("%016x", n.counter)
	return harness.RequestBody("bare-agent", harness.WireSpan(harness.WireSpanOptions{
		TraceID: strings.Repeat("e", 16) + id, SpanID: id, Name: "agent.turn", Kind: 1,
		Start: harness.Nano(day+"T10:00:00Z", 0), End: harness.Nano(day+"T10:00:00Z", 3000),
		Attributes: []harness.KeyValue{harness.Attribute("ctxflow.agent.operation", "invoke")}, Status: map[string]any{"code": 0},
	}))
}

// neverIndexEvents are the index "kb" (c1, c2 of doc-a; c3 and c5 of doc-b; c4 with no source; c5 deleted at 08:30) and
// the index "faq" (f1 of doc-c), all inserted at 08:00.
func neverIndexEvents() []indexChange {
	insert := func(index, chunk, doc, version string) indexChange {
		return indexChange{index: index, chunk: chunk, op: "insert", observedAt: retrievalAt("08:00:00"), sourceID: doc, sourceVersion: version}
	}
	deleteC5 := insert("kb", "c5", "doc-b", "b1")
	deleteC5.op, deleteC5.observedAt = "delete", retrievalAt("08:30:00")
	return []indexChange{
		insert("kb", "c1", "doc-a", "a1"), insert("kb", "c2", "doc-a", "a1"), insert("kb", "c3", "doc-b", "b1"),
		insert("kb", "c4", "", ""), insert("kb", "c5", "doc-b", "b1"), deleteC5, insert("faq", "f1", "doc-c", "c1"),
	}
}

// neverRead is the view of an environment as the account reads it, typed and as decoded JSON.
type neverRead struct {
	neverBody
	doc any
}

// neverSuite is the server and the fixtures of the never retrieved view.
type neverSuite struct {
	s *harness.Server
	neverFixtures
	// a is the environment of the first scenarios and its owner.
	a dataAccount
}

// ingest posts the bodies one by one with the ingest key of the account.
func (n *neverSuite) ingest(t *testing.T, a dataAccount, bodies ...map[string]any) {
	t.Helper()
	for _, body := range bodies {
		harness.IngestOK(t, n.s, a.tenant.Secret, body)
	}
}

// read reads the never retrieved view of the account with the query (the whole time when empty).
func (n *neverSuite) read(t *testing.T, a dataAccount, query string) neverRead {
	t.Helper()
	if query == "" {
		query = harness.Window
	}
	body, doc := readData[neverBody](t, n.s, a, "never-retrieved", query)
	return neverRead{body, doc}
}

// assertTotal fails unless the total of the view is the ratio of n over d, exactly.
func (r neverRead) assertTotal(t *testing.T, num, den int) {
	t.Helper()
	harness.AssertJSONEqual(t, "total", harness.JSONAt(t, r.doc, "result", "value", "total"), ratioText(num, den))
}

// chunkIDs lists the chunk ids of a page of the chunk level.
func chunkIDs(t *testing.T, p neverPage) []string {
	t.Helper()
	return harness.Pluck(pageItems[neverChunk](t, p, "chunks"), func(c neverChunk) string { return c.ChunkID })
}

func TestNeverRetrieved(t *testing.T) {
	t.Parallel()
	n := &neverSuite{s: harness.StartServer(t)}
	n.a = account(t, "never-a")
	n.ingest(t, n.a, n.indexBody(neverIndexEvents()),
		n.retrievalBody(t, "c1", "10:00:00", retrievalDay, ""), n.retrievalBody(t, "c3", "11:00:00", retrievalDay, ""),
		n.retrievalBody(t, "ghost", "11:30:00", retrievalDay, ""))

	t.Run("lists documents and chunks nobody retrieved, partial because one retrieved id is not in the index", n.partial)
	t.Run("pages with a cursor and rejects a cursor it did not issue", n.paging)
	t.Run("never reads another environment or tenant, and answers 404 / 401 for a stranger", n.isolation)
	t.Run("treats a document as retrieved when a retrieved item declares its source_id, and starts a live stretch at the re-insert", n.documentsBySource)
	t.Run("is unavailable when the retrieved ids are not chunk ids of the index", n.idsNotInIndex)
	t.Run("is unavailable, with null figures and what unlocks it, without retrieval ids or index writes", n.missingSignals)
}

// assertHealthTile fails unless the never retrieved tile of health counts chunks as the chunk level of the view does:
// the same value, status and reason over the same range.
func (n *neverSuite) assertHealthTile(t *testing.T, a dataAccount) {
	t.Helper()
	view := n.read(t, a, harness.Window+"&level=chunks").Result
	want := figureSaid{Status: view.Status, Reason: view.Reason}
	if view.Value != nil {
		want.Value = &view.Value.Total
	}
	health := harness.OK[struct {
		Tiles struct {
			NeverRetrieved figureOf[ratioFigure] `json:"never-retrieved"`
		} `json:"tiles"`
	}](t, harness.Get(t, n.s, a.cred, a.tenant.API()+"/health?"+harness.Window))
	assertSame(t, "never retrieved of health and of the chunk level", saidOf(health.Tiles.NeverRetrieved), want)
}

// sortedBy sorts decoded JSON objects by the text of one of their keys (a null sorts first).
func sortedBy(t *testing.T, items []any, key string) []any {
	t.Helper()
	text := func(item any) string { return fmt.Sprint(harness.JSONAt(t, item, key)) }
	return slices.SortedFunc(slices.Values(items), func(a, b any) int { return strings.Compare(text(a), text(b)) })
}

func (n *neverSuite) partial(t *testing.T) {
	docs := n.read(t, n.a, "")
	harness.Equal(t, "environmentId", docs.EnvironmentID, n.a.tenant.EnvironmentID)
	harness.AssertJSONEqual(t, "range", harness.JSONAt(t, docs.doc, "range"),
		`{"from":"`+harness.ISOText(time.Unix(0, 0))+`","to":"`+retrievalFarFuture+`","defaulted":false,"label":"`+
			harness.WindowFrom[:10]+` to `+harness.WindowTo[:10]+`"}`)
	// Live in the range: c1 c2 c3 c4 c5 f1 (6). Retrieved: c1, c3. Never: c2 c4 c5 f1 (4). Retrieved ids: c1, c3, ghost; 2
	// of 3 are chunk ids of the index. Retrieval id coverage: 3 of 3 retrievals.
	harness.Equal(t, "status", docs.Result.Status, "partial")
	docs.assertTotal(t, 4, 6)
	harness.AssertJSONEqual(t, "guard", harness.JSONAt(t, docs.doc, "result", "value", "guard"),
		`{"matchRate":`+ratioText(2, 3)+`,"retrievalIdCoverage":`+ratioText(3, 3)+`,"complete":false}`)
	// Both levels give 4 of 6 here; documentsBySource has the data where the tile has to choose.
	n.assertHealthTile(t, n.a)
	page := resultOf(t, docs.neverBody).Page
	if page.NextCursor != nil {
		t.Errorf("nextCursor %q, want none", *page.NextCursor)
	}
	harness.AssertJSONEqual(t, "documents", sortedBy(t, pageItems[any](t, page, "documents"), "sourceId"), `[
		{"sourceId":null,"sourceTitle":null,"indexCount":1,"liveChunks":1,"neverRetrievedChunks":1,"fullyNeverRetrieved":true,"inIndexSince":"`+retrievalSince+`"},
		{"sourceId":"doc-a","sourceTitle":null,"indexCount":1,"liveChunks":2,"neverRetrievedChunks":1,"fullyNeverRetrieved":false,"inIndexSince":"`+retrievalSince+`"},
		{"sourceId":"doc-b","sourceTitle":null,"indexCount":1,"liveChunks":2,"neverRetrievedChunks":1,"fullyNeverRetrieved":false,"inIndexSince":"`+retrievalSince+`"},
		{"sourceId":"doc-c","sourceTitle":null,"indexCount":1,"liveChunks":1,"neverRetrievedChunks":1,"fullyNeverRetrieved":true,"inIndexSince":"`+retrievalSince+`"}]`)

	chunks := n.read(t, n.a, harness.Window+"&level=chunks")
	rows := pageItems[any](t, resultOf(t, chunks.neverBody).Page, "chunks")
	harness.AssertJSONEqual(t, "chunks", sortedBy(t, rows, "chunkId"), `[
		{"chunkId":"c2","indexName":"kb","sourceId":"doc-a","sourceTitle":null,"version":"a1","inIndexSince":"`+retrievalSince+`"},
		{"chunkId":"c4","indexName":"kb","sourceId":null,"sourceTitle":null,"version":null,"inIndexSince":"`+retrievalSince+`"},
		{"chunkId":"c5","indexName":"kb","sourceId":"doc-b","sourceTitle":null,"version":"b1","inIndexSince":"`+retrievalSince+`"},
		{"chunkId":"f1","indexName":"faq","sourceId":"doc-c","sourceTitle":null,"version":"c1","inIndexSince":"`+retrievalSince+`"}]`)
}

func (n *neverSuite) paging(t *testing.T) {
	var seen []string
	cursor, pages := "", 0
	for {
		query := harness.Window + "&level=chunks&limit=3"
		if cursor != "" {
			query += "&cursor=" + url.QueryEscape(cursor)
		}
		page := resultOf(t, n.read(t, n.a, query).neverBody).Page
		seen = append(seen, chunkIDs(t, page)...)
		pages++
		if page.NextCursor == nil {
			break
		}
		cursor = *page.NextCursor
	}
	slices.Sort(seen)
	harness.Equal(t, "pages", pages, 2)
	harness.Equal(t, "chunks", seen, []string{"c2", "c4", "c5", "f1"})

	first := resultOf(t, n.read(t, n.a, harness.Window+"&limit=3").neverBody).Page
	harness.Equal(t, "documents on the first page", len(pageItems[any](t, first, "documents")), 3)
	next := harness.Deref(t, first.NextCursor, "nextCursor of the first page")
	second := resultOf(t, n.read(t, n.a, harness.Window+"&limit=3&cursor="+url.QueryEscape(next)).neverBody).Page
	harness.Equal(t, "documents on the second page", len(pageItems[any](t, second, "documents")), 1)
	if second.NextCursor != nil {
		t.Errorf("nextCursor of the second page %q, want none", *second.NextCursor)
	}

	harness.Get(t, n.s, n.a.cred, n.a.dataPath("never-retrieved", harness.Window+"&cursor=nope")).RequireStatus(t, http.StatusBadRequest)
	badRange := "from=" + retrievalAt("10:00:00") + "&to=" + retrievalAt("09:00:00")
	harness.Get(t, n.s, n.a.cred, n.a.dataPath("never-retrieved", badRange)).RequireStatus(t, http.StatusBadRequest)
}

func (n *neverSuite) isolation(t *testing.T) {
	// Same tenant, other environment: its c2 is retrieved there, not in a.
	other := dataAccount{harness.SeedEnvironment(t, n.a.tenant, "other"), n.a.cred}
	n.ingest(t, other,
		n.indexBody([]indexChange{{index: "kb", chunk: "c2", op: "insert", observedAt: retrievalAt("08:00:00"), sourceID: "doc-a"}}),
		n.retrievalBody(t, "c2", "10:00:00", retrievalDay, ""))
	// Other tenant, same ids, everything retrieved.
	b := account(t, "never-b")
	bodies := []map[string]any{n.indexBody(neverIndexEvents())}
	for _, chunk := range []string{"c1", "c2", "c3", "c4", "c5", "f1"} {
		bodies = append(bodies, n.retrievalBody(t, chunk, "10:00:00", retrievalDay, ""))
	}
	n.ingest(t, b, bodies...)

	n.read(t, n.a, "").assertTotal(t, 4, 6)
	known := n.read(t, other, "")
	harness.Equal(t, "status of the other environment", known.Result.Status, "available")
	known.assertTotal(t, 0, 1)
	// A known zero: an empty list, not an unavailable figure.
	harness.AssertJSONEqual(t, "items", harness.JSONAt(t, known.doc, "result", "value", "page", "items"), `[]`)
	n.assertHealthTile(t, other)
	n.read(t, b, "").assertTotal(t, 0, 6)

	path := n.a.dataPath("never-retrieved", harness.Window)
	harness.Get(t, n.s, b.cred, path).RequireStatus(t, http.StatusNotFound)
	harness.Raw(t, n.s, http.MethodGet, path, nil, nil).RequireStatus(t, http.StatusUnauthorized)
}

func (n *neverSuite) documentsBySource(t *testing.T) {
	a := account(t, "never-doc")
	row := func(chunk, op, clock, doc string) indexChange {
		return indexChange{index: "kb", chunk: chunk, op: op, observedAt: retrievalAt(clock), sourceID: doc}
	}
	n.ingest(t, a, n.indexBody([]indexChange{
		row("x1", "insert", "08:00:00", "doc-x"), row("x2", "insert", "08:00:00", "doc-x"), row("y1", "insert", "07:30:00", "doc-y"),
		row("z1", "insert", "08:00:00", "doc-z"), row("z2", "insert", "08:00:00", "doc-z"),
		// Deleted and inserted again: live since 08:00, not since 07:00.
		row("r1", "insert", "07:00:00", "doc-y"), row("r1", "delete", "07:30:00", "doc-y"), row("r1", "insert", "08:00:00", "doc-y"),
		// Inserted and deleted at the same instant: never live.
		row("e1", "insert", "08:00:00", "doc-e"), row("e1", "delete", "08:00:00", "doc-e"),
	}),
		// x1 by its id (the item declares doc-x); an id that is no chunk of the index declares doc-z.
		n.retrievalBody(t, "x1", "10:00:00", retrievalDay, "doc-x"), n.retrievalBody(t, "other", "11:00:00", retrievalDay, "doc-z"))
	// Live: x1 x2 y1 z1 z2 r1 (6). Documents: doc-x and doc-z are retrieved by source_id, so only doc-y (y1, r1) is
	// listed: 2 never of 6. Retrieved ids: x1, other; 1 of 2 is an index chunk id.
	docs := n.read(t, a, "")
	harness.Equal(t, "status", docs.Result.Status, "partial")
	docs.assertTotal(t, 2, 6)
	harness.AssertJSONEqual(t, "matchRate", harness.JSONAt(t, docs.doc, "result", "value", "guard", "matchRate"), ratioText(1, 2))
	harness.AssertJSONEqual(t, "documents", harness.JSONAt(t, docs.doc, "result", "value", "page", "items"), `[{
		"sourceId":"doc-y","sourceTitle":null,"indexCount":1,"liveChunks":2,"neverRetrievedChunks":2,"fullyNeverRetrieved":true,
		"inIndexSince":"`+retrievalDay+`T07:30:00.000Z"}]`)
	// Chunks keep the chunk-id rule: never = x2 y1 z1 z2 r1 (5 of 6), oldest first (y1 07:30, then 08:00).
	chunks := n.read(t, a, harness.Window+"&level=chunks")
	chunks.assertTotal(t, 5, 6)
	items := pageItems[neverChunk](t, resultOf(t, chunks.neverBody).Page, "chunks")
	harness.Equal(t, "oldest chunk", harness.First(t, items, "chunks"), neverChunk{"y1", retrievalDay + "T07:30:00.000Z"})
	for _, c := range items[1:] {
		harness.Equal(t, "in index since of "+c.ChunkID, c.InIndexSince, retrievalSince)
	}
	ids := chunkIDs(t, resultOf(t, chunks.neverBody).Page)
	slices.Sort(ids)
	harness.Equal(t, "chunks", ids, []string{"r1", "x2", "y1", "z1", "z2"})
	// The tile counts chunks: 5 of 6, not the 2 of 6 of the documents.
	n.assertHealthTile(t, a)
}

func (n *neverSuite) idsNotInIndex(t *testing.T) {
	a := account(t, "never-zero")
	n.ingest(t, a,
		n.indexBody([]indexChange{{index: "kb", chunk: "chunk-1", op: "insert", observedAt: retrievalAt("08:00:00")}}),
		n.retrievalBody(t, "some-other-id", "10:00:00", retrievalDay, ""))
	res := n.read(t, a, "").Result
	assertUnavailable(t, "result", res, "document.id")
	harness.AssertSubstring(t, "reason", res.Reason, "do not match the index chunk ids")
	n.assertHealthTile(t, a)
}

func (n *neverSuite) missingSignals(t *testing.T) {
	// Agent turns only: both signals are missing.
	bare := account(t, "never-s1")
	n.ingest(t, bare, n.agentOnlyBody(retrievalDay))
	none := n.read(t, bare, "").Result
	assertUnavailable(t, "agent turns only", none, "Retrieval with IDs")
	harness.AssertSubstring(t, "unlockedBy", none.UnlockedBy, "Index writes")
	// The guide section of the first missing signal (retrieval ids).
	harness.Equal(t, "docsPath", none.DocsPath, new(retrievalGuide))

	// Retrieval with ids but no index writes: only index writes is missing.
	noIndex := account(t, "never-no-index-writes")
	n.ingest(t, noIndex, n.retrievalBody(t, "c1", "10:00:00", retrievalDay, ""))
	indexWrites := n.read(t, noIndex, "").Result
	assertUnavailable(t, "no index writes", indexWrites, "Index writes")
	harness.AssertNoSubstring(t, "unlockedBy", indexWrites.UnlockedBy, "Retrieval with IDs")
	harness.Equal(t, "docsPath", indexWrites.DocsPath, new(ingestionGuide))

	// Index events but no retrieval with ids: only retrieval ids is missing.
	noRetrieval := account(t, "never-no-retrieval-ids")
	n.ingest(t, noRetrieval, n.indexBody(neverIndexEvents()))
	retrievalIDs := n.read(t, noRetrieval, "").Result
	assertUnavailable(t, "no retrieval ids", retrievalIDs, "Retrieval with IDs")
	harness.AssertNoSubstring(t, "unlockedBy", retrievalIDs.UnlockedBy, "Index writes")
	for _, a := range []dataAccount{bare, noIndex, noRetrieval} {
		n.assertHealthTile(t, a)
	}
}

// neverRange is the environment of the range scenario: the ledger stamps the receipt time on its own clock, so the
// scenario is built on it, not on the fixture day.
type neverRange struct {
	*neverSuite
	// tStart is after the index events and before every retrieval, tMid between the retrievals, beforeIndex before the
	// index events.
	tStart, tMid, beforeIndex string
}

func TestNeverRetrievedRange(t *testing.T) {
	t.Parallel()
	r := &neverRange{neverSuite: &neverSuite{s: harness.StartServer(t)}}
	r.a = account(t, "never-range")
	base := time.Now()
	// The events of the index scenario moved to the hours before now: 08:00 -> base - 3 h, 08:30 -> base - 2.5 h.
	eightAM := harness.ParseTime(t, retrievalAt("08:00:00"))
	events := neverIndexEvents()
	for i := range events {
		events[i].observedAt = harness.ISOText(base.Add(-3*time.Hour + harness.ParseTime(t, events[i].observedAt).Sub(eightAM)))
	}
	r.beforeIndex = harness.ISOText(base.Add(-4 * time.Hour))
	r.ingest(t, r.a, r.indexBody(events))
	pause := func() { time.Sleep(50 * time.Millisecond) }
	pause()
	r.tStart = harness.ISOText(time.Now())
	pause()
	r.ingest(t, r.a, r.retrievalBody(t, "c1", "10:00:00", retrievalDay, ""))
	pause()
	r.tMid = harness.ISOText(time.Now())
	pause()
	r.ingest(t, r.a, r.retrievalBody(t, "c3", "11:00:00", retrievalDay, ""), r.retrievalBody(t, "ghost", "11:30:00", retrievalDay, ""))

	t.Run("applies the range: a chunk deleted before `from` is not live in it, and retrievals received outside it do not count", r.appliesRange)
	t.Run("is unavailable, with no figure, when no chunk is live in the range", r.noChunkLive)
}

func (r *neverRange) appliesRange(t *testing.T) {
	// From tStart (after the index events and before every retrieval): c5 was deleted before it, so live = c1 c2 c3 c4 f1
	// (5). Retrieved in range: c1, c3, ghost. Never: c2 c4 f1 (3).
	from := r.read(t, r.a, "from="+r.tStart+"&to="+retrievalFarFuture)
	harness.AssertJSONEqual(t, "range", harness.JSONAt(t, from.doc, "range"), `{"from":"`+r.tStart+`","to":"`+retrievalFarFuture+
		`","defaulted":false,"label":"`+r.tStart[:10]+" "+r.tStart[11:16]+` UTC to `+harness.WindowTo[:10]+`"}`)
	// A half window is defaulted (to is now, from is to minus 24 hours), and the range says so.
	for _, half := range []string{"from=" + r.tStart, "to=" + r.tMid} {
		body := harness.Decode[struct {
			Range struct {
				Defaulted bool `json:"defaulted"`
			} `json:"range"`
		}](t, harness.Get(t, r.s, r.a.cred, r.a.dataPath("never-retrieved", half)).RequireStatus(t, http.StatusOK))
		harness.Equal(t, "defaulted", body.Range.Defaulted, true)
	}
	from.assertTotal(t, 3, 5)

	// To tMid (exclusive): only c1 was retrieved, and its id is in the index (1 of 1), so the figure is available. Live
	// before it: c1 c2 c3 c4 c5 f1 (6); never: c2 c3 c4 c5 f1 (5).
	to := r.read(t, r.a, "from="+harness.WindowFrom+"&to="+r.tMid)
	harness.Equal(t, "status", to.Result.Status, "available")
	if to.Result.Reason != nil {
		t.Errorf("reason %q, want none", *to.Result.Reason)
	}
	harness.AssertJSONEqual(t, "guard", harness.JSONAt(t, to.doc, "result", "value", "guard", "matchRate"), ratioText(1, 1))
	harness.Equal(t, "complete", resultOf(t, to.neverBody).Guard.Complete, true)
	to.assertTotal(t, 5, 6)
}

func (r *neverRange) noChunkLive(t *testing.T) {
	res := r.read(t, r.a, "from="+harness.WindowFrom+"&to="+r.beforeIndex).Result
	assertUnavailable(t, "result", res, "")
	harness.AssertSubstring(t, "reason", res.Reason, "No live chunks")
	if res.UnlockedBy != nil {
		t.Errorf("unlockedBy %q, want none", *res.UnlockedBy)
	}
}
