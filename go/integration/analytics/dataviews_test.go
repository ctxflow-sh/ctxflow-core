//go:build integration

package analytics

import (
	"fmt"
	"math"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// The day of the observer events of the main scenario (in the past: "now" figures are read at the `to` of the query),
// the next day, the window of both days (`to` exclusive) and its end.
const (
	dvDay     = "2026-10-20"
	dvNextDay = "2026-10-21"
	dvRange   = "from=2026-10-20T00:00:00.000Z&to=2026-10-22T00:00:00.000Z"
	dvTo      = "2026-10-22T00:00:00.000Z"
	dvLabel   = "2026-10-20 to 2026-10-22"
)

// observed is an index event (an index write: ingest.upsert or ingest.delete of a chunk) or a source event (a source
// read: ingest.parse, or an ingest.delete with no chunk ids) of the pipeline, as the SDK writes it.
type observed struct {
	// source is true for a source event, whose name is the source name; an index event names an index.
	source bool
	name   string
	// key is the chunk id of an index event and the source id of a source event.
	key, op string
	// at is the end of the span (HH:MM:SS of day, default dvDay).
	at, day string
	// hash is ctxflow.source_hash: the declared source hash of a chunk, or the hash of a source.
	hash string
	// sourceID, idMode and textHash are declared by an index event; version is ctxflow.source_version.
	sourceID, version, idMode, textHash string
	// run is ctxflow.pipeline.id, the pipeline run of the write; without it the run is the trace of the span.
	run string
}

// observedIndex is an index event of the main scenario (index kb-main).
func observedIndex(key, op, at string) observed {
	return observed{name: "kb-main", key: key, op: op, at: at}
}

// observedSource is a source event of the main scenario (source kb-git).
func observedSource(key, op, at string) observed {
	return observed{source: true, name: "kb-git", key: key, op: op, at: at}
}

// declaring is the event with the declared source of a chunk: its document, hash, version v1 and text hash.
func (o observed) declaring(doc, hash, text string) observed {
	o.sourceID, o.hash, o.textHash, o.version, o.idMode = doc, hash, text, "v1", "default"
	return o
}

func (o observed) deterministic() observed     { o.idMode = "deterministic"; return o }
func (o observed) hashed(hash string) observed { o.hash = hash; return o }
func (o observed) text(text string) observed   { o.textHash = text; return o }
func (o observed) versioned(v string) observed { o.version = v; return o }
func (o observed) onDay(day string) observed   { o.day = day; return o }
func (o observed) of(name string) observed     { o.name = name; return o }
func (o observed) inRun(run string) observed   { o.run = run; return o }

// operation is the ingest operation the event is written with.
func (o observed) operation() string {
	switch {
	case o.op == "delete":
		return "delete"
	case o.source:
		return "parse"
	}
	return "upsert"
}

// attributes are the ctxflow keys of the span of the event.
func (o observed) attributes() []harness.KeyValue {
	attrs := []harness.KeyValue{harness.Attribute("ctxflow.ingest.operation", o.operation())}
	add := func(key, value string) {
		if value != "" {
			attrs = append(attrs, harness.Attribute(key, value))
		}
	}
	if o.source {
		add("ctxflow.source_id", o.key)
		add("ctxflow.source_hash", o.hash)
		add("ctxflow.source_version", o.version)
		return attrs
	}
	add("ctxflow.source_id", o.sourceID)
	add("ctxflow.source_version", o.version)
	if o.op != "delete" {
		add("ctxflow.source_hash", o.hash)
	}
	add("ctxflow.id_mode", o.idMode)
	add("ctxflow.pipeline.id", o.run)
	attrs = append(attrs, harness.StringList("ctxflow.chunks.ids", []string{o.key}))
	if o.textHash != "" {
		attrs = append(attrs, harness.StringList("ctxflow.chunks.text_hashes", []string{o.textHash}))
	}
	return attrs
}

// observedBody is one OTLP request with the ingestion spans of the events, one resource per name. The span ends at the
// event time, and a source read also starts there, so that the lag does not depend on which of the two times of a read
// counts; spans take the ids from next.
func observedBody(next *int, events []observed) map[string]any {
	var names []string
	bySpan := map[string][]harness.OTLPSpan{}
	for _, e := range events {
		if !slices.Contains(names, e.name) {
			names = append(names, e.name)
		}
		*next++
		id := fmt.Sprintf("%016x", *next)
		at := eventDay(e.day) + "T" + e.at + ".000000Z"
		start := harness.Nano(at, -1000)
		if e.source {
			start = harness.Nano(at, 0)
		}
		bySpan[e.name] = append(bySpan[e.name], harness.WireSpan(harness.WireSpanOptions{
			TraceID: strings.Repeat("b", 16) + id, SpanID: id, Name: "ingest." + e.operation(), Kind: 1,
			Start: start, End: harness.Nano(at, 0), Attributes: e.attributes(), Status: map[string]any{"code": 0},
		}))
	}
	return harness.ServicesExport(names, bySpan)
}

// eventDay is the day of an event: the day set, else the day of the main scenario.
func eventDay(day string) string {
	if day == "" {
		return dvDay
	}
	return day
}

// hashLabel is a sha256-looking hash from a short label.
func hashLabel(label string) string { return (label + strings.Repeat("0", 64))[:64] }

var (
	hA1, hB1, hB2, hC1, hC2 = hashLabel("a1"), hashLabel("b1"), hashLabel("b2"), hashLabel("c1"), hashLabel("c2")
	hD1, hE1, hG1, hH1      = hashLabel("d1"), hashLabel("e1"), hashLabel("91"), hashLabel("81")
)

// The main scenario, every time at 2026-10-20 (UTC) unless a day is set, polls every 10 s. The snapshot poller
// (observer) diffs snapshots: a chunk that keeps its id through a re-ingestion emits no event, only a chunk whose id
// changes shows up (a delete and an insert).
//
// Index writes, kb-main and faq:
//
//	08:00:00 inserts c1, c2, c14 (doc/a), c3 (doc/b), c4 (no declared source), c5, c11 (doc/c, id_mode deterministic),
//	  c7 (doc/e), c9 (doc/g), c10 (doc/h); faq: c6 (doc/d)
//	09:00:00 re-ingestion of doc/a and doc/c: deletes c1 and c5 (no declared source: it comes from their previous
//	  event); 09:00:10 inserts c1x and c5b (same text, new ids). c2, c14 and c11 keep their ids and emit nothing.
//	The 08:00:00 inserts are one pipeline run and the 09:00:10 inserts another one.
//	10:00:00 update c4; 11:00:40 delete c7; next day 08:00:00 update c3 (doc/b, version 2)
//
// Source reads, kb-git (and wiki for the versions-only one), all content-hashes unless said:
//
//	a insert 07:59:00; b insert 07:59:30, update next day 07:58:00; c insert 07:59:50, update 09:30:00 (the index never
//	gets it); d insert 08:00:30; e insert 07:59:00, delete 11:00:00; f insert 08:00:00 at versions-only (no hash);
//	g insert 07:59:00, delete 12:00:00 (chunk c9 stays); h insert 08:00:00.
func indexEvents() []observed {
	return []observed{
		observedIndex("c1", "insert", "08:00:00").declaring("doc/a", hA1, "t1").inRun("load"),
		observedIndex("c2", "insert", "08:00:00").declaring("doc/a", hA1, "t2").inRun("load"),
		observedIndex("c14", "insert", "08:00:00").declaring("doc/a", hA1, "t14").inRun("load"),
		observedIndex("c3", "insert", "08:00:00").declaring("doc/b", hB1, "t3").inRun("load"),
		observedIndex("c4", "insert", "08:00:00").text("t4").inRun("load"),
		observedIndex("c5", "insert", "08:00:00").declaring("doc/c", hC1, "t5").deterministic().inRun("load"),
		observedIndex("c11", "insert", "08:00:00").declaring("doc/c", hC1, "t11").deterministic().inRun("load"),
		observedIndex("c7", "insert", "08:00:00").declaring("doc/e", hE1, "t7").inRun("load"),
		observedIndex("c9", "insert", "08:00:00").declaring("doc/g", hG1, "t9").inRun("load"),
		observedIndex("c10", "insert", "08:00:00").declaring("doc/h", hH1, "t10").inRun("load"),
		observedIndex("c6", "insert", "08:00:00").of("faq").declaring("doc/d", hD1, "t6").inRun("load"),
		observedIndex("c1", "delete", "09:00:00"),
		observedIndex("c5", "delete", "09:00:00"),
		observedIndex("c1x", "insert", "09:00:10").declaring("doc/a", hA1, "t1").inRun("reload"),
		observedIndex("c5b", "insert", "09:00:10").declaring("doc/c", hC1, "t5").deterministic().inRun("reload"),
		observedIndex("c4", "update", "10:00:00").text("t4b"),
		observedIndex("c7", "delete", "11:00:40"),
		observedIndex("c3", "update", "08:00:00").onDay(dvNextDay).declaring("doc/b", hB2, "t3b").versioned("v2"),
	}
}

// sourceEvents are the source reads of the main scenario.
func sourceEvents() []observed {
	return []observed{
		observedSource("doc/a", "insert", "07:59:00").hashed(hA1),
		observedSource("doc/b", "insert", "07:59:30").hashed(hB1),
		observedSource("doc/b", "update", "07:58:00").onDay(dvNextDay).hashed(hB2),
		observedSource("doc/c", "insert", "07:59:50").hashed(hC1),
		observedSource("doc/c", "update", "09:30:00").hashed(hC2),
		observedSource("doc/d", "insert", "08:00:30").hashed(hD1),
		observedSource("doc/e", "insert", "07:59:00").hashed(hE1),
		observedSource("doc/e", "delete", "11:00:00"),
		observedSource("doc/f", "insert", "08:00:00").of("wiki").versioned("1731923400123456789:48211"),
		observedSource("doc/g", "insert", "07:59:00").hashed(hG1),
		observedSource("doc/g", "delete", "12:00:00"),
		observedSource("doc/h", "insert", "08:00:00").hashed(hH1),
	}
}

// noiseEvents are events of other scopes, on the ids of the main scenario: they must not change one figure of it.
func noiseEvents() []observed {
	return []observed{
		observedIndex("c1", "insert", "08:30:00").declaring("doc/a", hashLabel("ff"), "tz"),
		observedIndex("zz", "insert", "08:30:00").declaring("doc/z", hashLabel("fe"), "tz2"),
		observedIndex("c2", "delete", "08:31:00"),
		observedSource("doc/a", "delete", "08:40:00"),
		observedSource("doc/z", "insert", "08:20:00").hashed(hashLabel("fe")),
	}
}

// dataViews is the main scenario and the scopes around it, read through the index health and the sources.
type dataViews struct {
	s                                *harness.Server
	nextSpan                         int
	main, otherEnv, otherTenant      dataAccount
	healthBeforeNoise, sourcesBefore any
}

// account seeds a tenant with its signed-in owner.
func account(t *testing.T, label string) dataAccount {
	t.Helper()
	tenant := harness.SeedTenant(t, label)
	return dataAccount{tenant, harness.OwnerCredential(t, tenant)}
}

// ingest posts the events of the environment of the account as one request.
func (d *dataViews) ingest(t *testing.T, a dataAccount, events ...observed) {
	t.Helper()
	harness.IngestOK(t, d.s, a.tenant.Secret, observedBody(&d.nextSpan, events))
}

// indexHealthBody is GET .../data/index-health.
type indexHealthBody struct {
	EnvironmentID string    `json:"environmentId"`
	AsOf          string    `json:"asOf"`
	Range         viewRange `json:"range"`
	Coverage      struct {
		Total   figureOf[ratioFigure] `json:"total"`
		Indexes []indexCoverageRow    `json:"indexes"`
	} `json:"coverage"`
	IDStability figureOf[any] `json:"idStability"`
	Daily       figureOf[struct {
		Total int              `json:"total"`
		Days  []map[string]any `json:"days"`
	}] `json:"daily"`
	Lag figureOf[lagFigure] `json:"lag"`
}

// indexCoverageRow is the declared-source coverage of one index.
type indexCoverageRow struct {
	IndexName  string                `json:"indexName"`
	Level      string                `json:"level"`
	LiveChunks int                   `json:"liveChunks"`
	Coverage   figureOf[ratioFigure] `json:"coverage"`
}

// viewRange is the range a view applied.
type viewRange struct {
	From      string `json:"from"`
	To        string `json:"to"`
	Defaulted bool   `json:"defaulted"`
	Label     string `json:"label"`
}

func TestIndexHealthAndSources(t *testing.T) {
	t.Parallel()
	d := &dataViews{s: harness.StartServer(t)}
	d.main = account(t, "dv-main")
	d.ingest(t, d.main, indexEvents()...)
	d.ingest(t, d.main, sourceEvents()...)
	_, d.healthBeforeNoise = readData[indexHealthBody](t, d.s, d.main, "index-health", dvRange)
	_, d.sourcesBefore = readData[sourcesBody](t, d.s, d.main, "sources", dvRange)
	// Events of another environment of the same project and of another tenant, on the same ids.
	d.otherEnv = dataAccount{harness.SeedEnvironment(t, d.main.tenant, "dv-env2"), d.main.cred}
	d.ingest(t, d.otherEnv, noiseEvents()...)
	d.otherTenant = account(t, "dv-other")
	d.ingest(t, d.otherTenant, noiseEvents()...)

	t.Run("index-health", func(t *testing.T) {
		t.Run("returns the figures of the fixture", d.healthFigures)
		t.Run("is not changed by another environment or another tenant", d.healthIsolation)
		t.Run("is n/a without index events, with the integration that unlocks it", d.healthWithoutIndex)
		t.Run("is n/a without source events for the lag only", d.healthWithoutSources)
		t.Run("is n/a in an environment with no index or source events at all", d.healthWithoutEvents)
	})
	t.Run("sources", func(t *testing.T) {
		t.Run("returns the totals, the rows and the order of the fixture", d.sourcesFixture)
		t.Run("counts a source as changed only inside the range", d.sourcesInRange)
		t.Run("is not changed by another environment or another tenant", d.sourcesIsolation)
		t.Run("is n/a in the index columns without index events", d.sourcesWithoutIndex)
		t.Run("is n/a without source events", d.sourcesWithoutSources)
		t.Run("is n/a, never behind or pending, when the index declares no source_hash", d.sourcesWithoutIndexHash)
	})
}

func (d *dataViews) healthFigures(t *testing.T) {
	view, doc := readData[indexHealthBody](t, d.s, d.main, "index-health", dvRange)
	harness.Equal(t, "environmentId", view.EnvironmentID, d.main.tenant.EnvironmentID)
	harness.Equal(t, "asOf", view.AsOf, dvTo)
	dayRange := `{"from":"2026-10-20T00:00:00.000Z","to":"` + dvTo + `","defaulted":false,"label":"` + dvLabel + `"}`
	harness.AssertJSONEqual(t, "range", harness.JSONAt(t, doc, "range"), dayRange)

	// declared-source coverage: live chunks at `to` that declare source_id and source_version.
	harness.AssertJSONEqual(t, "coverage.total", harness.JSONAt(t, doc, "coverage", "total"),
		`{"status":"available","value":{"numerator":9,"denominator":10,"ratio":0.9},"reason":null,"unlockedBy":null,"docsPath":null}`)
	available := func(n, d int) string {
		return `{"status":"available","value":` + ratioText(n, d) + `,"reason":null,"unlockedBy":null,"docsPath":null}`
	}
	harness.AssertJSONEqual(t, "coverage per index", harness.JSONAt(t, doc, "coverage", "indexes"), `[
		{"indexName":"faq","level":"content-hashes","liveChunks":1,"coverage":`+available(1, 1)+`},
		{"indexName":"kb-main","level":"content-hashes","liveChunks":9,"coverage":`+available(8, 9)+`}]`)

	// ID stability: the reload wrote doc/a and doc/c again, unchanged, and each repeated text got a new chunk id: c1x for
	// c1 (default ids) and c5b for c5 (deterministic ids). The chunks it did not write again do not count.
	harness.Equal(t, "idStability status", view.IDStability.Status, "available")
	harness.AssertJSONEqual(t, "idStability", harness.JSONAt(t, doc, "idStability", "value"), `[
		{"idMode":"default","stability":`+available(0, 1)+`},
		{"idMode":"deterministic","stability":`+available(0, 1)+`}]`)

	// Changes per day: a pipeline write has no baseline mark, so c10 is an ordinary insert.
	harness.Equal(t, "daily status", view.Daily.Status, "available")
	harness.AssertJSONEqual(t, "daily value", harness.JSONAt(t, doc, "daily", "value"), `{"range":`+dayRange+`,"total":18,"peak":17,"days":[
		{"day":"2026-10-20","inserts":13,"updates":1,"deletes":3,"total":17,"baselines":0},
		{"day":"2026-10-21","inserts":0,"updates":1,"deletes":0,"total":1,"baselines":0}]}`)

	// Lag: no source read declares when its source changed, so every change is counted from its first read. In seconds
	// to the first write of the version: doc/a 60, doc/b 30 and 120 (two versions), doc/c 10, doc/e 60, doc/g 60 and
	// doc/h 0; doc/d was written before it was read (negative, not measured). The new hash of doc/c and the version of
	// doc/f were never written: pending, the oldest read on 2026-10-20 at 08:00:00.
	lag := harness.Deref(t, view.Lag.Value, "lag")
	assertNotMeasured(t, "lag.fromChange", lag.FromChange)
	read := harness.Deref(t, lag.FromRead.Value, "lag.fromRead")
	harness.Equal(t, "lag.fromRead measured, median and max",
		[3]float64{float64(read.Measured), harness.Deref(t, read.MedianSeconds, "median"), harness.Deref(t, read.MaxS, "max")},
		[3]float64{7, 60, 120})
	// The percentile method is not specified: nearest rank gives 120, linear interpolation 102.
	if p95 := harness.Deref(t, read.P95Seconds, "p95"); p95 != 120 && math.Abs(p95-102) > 1e-6 {
		t.Errorf("lag.fromRead p95 %v, want 102 or 120", p95)
	}
	harness.Equal(t, "lag.initialLoad", lag.InitialLoad, 0)
	harness.Equal(t, "lag.pending count", lag.Pending.Count, 2)
	harness.Equal(t, "lag.pending oldestAgeS", harness.Deref(t, lag.Pending.OldestAgeS, "oldestAgeS"), float64(40*3600))
}

func (d *dataViews) healthIsolation(t *testing.T) {
	// The figures were read before the events of the other scopes were ingested.
	_, doc := readData[indexHealthBody](t, d.s, d.main, "index-health", dvRange)
	harness.Equal(t, "index health of the main environment", doc, d.healthBeforeNoise)
	env2, env2Doc := readData[indexHealthBody](t, d.s, d.otherEnv, "index-health", dvRange)
	tenant2, _ := readData[indexHealthBody](t, d.s, d.otherTenant, "index-health", dvRange)
	harness.AssertJSONEqual(t, "coverage of the other environment", harness.JSONAt(t, env2Doc, "coverage", "total", "value"), ratioText(2, 2))
	liveChunks := func(v indexHealthBody) []int {
		return harness.Pluck(v.Coverage.Indexes, func(i indexCoverageRow) int { return i.LiveChunks })
	}
	harness.Equal(t, "live chunks of the other environment", liveChunks(env2), []int{2})
	harness.Equal(t, "live chunks of the other tenant", liveChunks(tenant2), []int{2})
	harness.Equal(t, "changes of the other environment", harness.Deref(t, env2.Daily.Value, "daily").Total, 3)
	// Another tenant's environment is not found, never an empty view.
	harness.Get(t, d.s, d.main.cred, d.otherTenant.dataPath("index-health", harness.Window)).RequireStatus(t, 404)
}

func (d *dataViews) healthWithoutIndex(t *testing.T) {
	a := account(t, "dv-source-reads-only")
	d.ingest(t, a, observedSource("doc/a", "insert", "08:00:00").hashed(hA1))
	view, _ := readData[indexHealthBody](t, d.s, a, "index-health", dvRange)
	harness.Equal(t, "indexes", view.Coverage.Indexes, []indexCoverageRow{})
	for name, f := range map[string]anyFigure{"coverage": view.Coverage.Total, "idStability": view.IDStability, "daily": view.Daily, "lag": view.Lag} {
		assertUnavailable(t, name, f, "Index writes")
	}
}

func (d *dataViews) healthWithoutSources(t *testing.T) {
	a := account(t, "dv-index-writes-only")
	d.ingest(t, a, observedIndex("c1", "insert", "08:00:00").declaring("doc/a", hA1, "t1"))
	view, doc := readData[indexHealthBody](t, d.s, a, "index-health", dvRange)
	harness.Equal(t, "coverage status", view.Coverage.Total.Status, "available")
	harness.AssertJSONEqual(t, "coverage", harness.JSONAt(t, doc, "coverage", "total", "value"), ratioText(1, 1))
	assertUnavailable(t, "lag", view.Lag, "Source reads")
	// One write, so nothing was re-ingested: the stability is unavailable, never 0 % or 100 %.
	assertUnavailable(t, "idStability", view.IDStability, "")
}

func (d *dataViews) healthWithoutEvents(t *testing.T) {
	view, _ := readData[indexHealthBody](t, d.s, account(t, "dv-none"), "index-health", dvRange)
	harness.Equal(t, "coverage status", view.Coverage.Total.Status, "unavailable")
	harness.AssertSubstring(t, "lag unlockedBy", view.Lag.UnlockedBy, "Index writes")
	harness.AssertSubstring(t, "lag unlockedBy", view.Lag.UnlockedBy, "Source reads")
}

// sourceRow is a source of GET .../data/sources.
type sourceRow struct {
	SourceID            string         `json:"sourceId"`
	SourceName          string         `json:"sourceName"`
	Version             *string        `json:"version"`
	Op                  string         `json:"op"`
	Level               string         `json:"level"`
	Hash                *string        `json:"hash"`
	LastChangedAt       string         `json:"lastChangedAt"`
	FirstObservedAt     string         `json:"firstObservedAt"`
	LiveChunks          figureOf[int]  `json:"liveChunks"`
	IndexUpToDate       figureOf[bool] `json:"indexUpToDate"`
	DeletedStillIndexed figureOf[bool] `json:"deletedStillIndexed"`
}

// sourcesBody is GET .../data/sources.
type sourcesBody struct {
	Sort       string                   `json:"sort"`
	Range      viewRange                `json:"range"`
	Totals     map[string]figureOf[int] `json:"totals"`
	Items      []sourceRow              `json:"items"`
	NextCursor *string                  `json:"nextCursor"`
}

// sourceBrief is the compact view of a row the assertions compare: the figures are nil when they are not available.
type sourceBrief struct {
	ID, Name, Op, Level string
	Live                *int
	UpToDate, Deleted   *bool
}

// briefOfSource is the sourceBrief of a row.
func briefOfSource(r sourceRow) sourceBrief {
	return sourceBrief{r.SourceID, r.SourceName, r.Op, r.Level, r.LiveChunks.Value, r.IndexUpToDate.Value, r.DeletedStillIndexed.Value}
}

// total is the value of a total of the sources view; the test fails when the total has none.
func total(t *testing.T, v sourcesBody, name string) int {
	t.Helper()
	return harness.Deref(t, v.Totals[name].Value, "total "+name)
}

func (d *dataViews) sourcesFixture(t *testing.T) {
	view, doc := readData[sourcesBody](t, d.s, d.main, "sources", dvRange+"&limit=5")
	harness.Equal(t, "sort", view.Sort, "deleted_indexed_first")
	harness.Equal(t, "range label", view.Range.Label, dvLabel)
	harness.Equal(t, "totals", [4]int{total(t, view, "observed"), total(t, view, "changedInRange"), total(t, view, "deletedStillIndexed"), total(t, view, "indexBehind")}, [4]int{8, 8, 1, 1})
	// Deleted with live chunks (g), index behind (c), then the newest change first. A source read of an ingestion is
	// always an update (it reads on every run).
	harness.Equal(t, "first page", harness.Pluck(view.Items, briefOfSource), []sourceBrief{
		{"doc/g", "kb-git", "delete", "versions-only", new(1), new(false), new(true)},
		{"doc/c", "kb-git", "update", "content-hashes", new(2), new(false), new(false)},
		{"doc/b", "kb-git", "update", "content-hashes", new(1), new(true), new(false)},
		{"doc/e", "kb-git", "delete", "versions-only", new(0), new(true), new(false)},
		{"doc/d", "kb-git", "update", "content-hashes", new(1), new(true), new(false)},
	})
	cursor := harness.Deref(t, view.NextCursor, "nextCursor")
	g := harness.First(t, view.Items, "the first source")
	if g.Hash != nil {
		t.Errorf("hash of doc/g %q, want none", *g.Hash)
	}
	harness.Equal(t, "lastChangedAt of doc/g", g.LastChangedAt, dvDay+"T12:00:00.000000Z")

	page2, doc2 := readData[sourcesBody](t, d.s, d.main, "sources", dvRange+"&limit=5&cursor="+url.QueryEscape(cursor))
	// versions-only: the version has no hash, so "index up to date" is unknown (nil), not false.
	harness.Equal(t, "second page", harness.Pluck(page2.Items, briefOfSource), []sourceBrief{
		{"doc/h", "kb-git", "update", "content-hashes", new(1), new(true), new(false)},
		{"doc/f", "wiki", "update", "versions-only", new(0), nil, new(false)},
		{"doc/a", "kb-git", "update", "content-hashes", new(3), new(true), new(false)},
	})
	if page2.NextCursor != nil {
		t.Errorf("nextCursor of the second page %q, want none", *page2.NextCursor)
	}
	harness.Equal(t, "totals of the second page", harness.JSONAt(t, doc2, "totals"), harness.JSONAt(t, doc, "totals"))
	if len(page2.Items) != 3 {
		t.Fatalf("%d sources on the second page, want 3", len(page2.Items))
	}
	h, f := page2.Items[0], page2.Items[1]
	harness.Equal(t, "indexUpToDate status of doc/f", f.IndexUpToDate.Status, "unavailable")
	harness.AssertSubstring(t, "indexUpToDate unlockedBy of doc/f", f.IndexUpToDate.UnlockedBy, "ctxflow.source_hash")
	harness.Equal(t, "times of doc/h", [2]string{h.LastChangedAt, h.FirstObservedAt}, [2]string{dvDay + "T08:00:00.000000Z", dvDay + "T08:00:00.000000Z"})
}

func (d *dataViews) sourcesInRange(t *testing.T) {
	view, _ := readData[sourcesBody](t, d.s, d.main, "sources", "from="+dvNextDay+"T00:00:00.000Z&to="+dvTo)
	// Only doc/b changed on the second day; the state ("now") is still the one at `to`.
	harness.Equal(t, "observed and changed", [2]int{total(t, view, "observed"), total(t, view, "changedInRange")}, [2]int{8, 1})
}

func (d *dataViews) sourcesIsolation(t *testing.T) {
	view, doc := readData[sourcesBody](t, d.s, d.main, "sources", dvRange)
	harness.Equal(t, "sources of the main environment", doc, d.sourcesBefore)
	harness.Equal(t, "observed", total(t, view, "observed"), 8)
	if slices.ContainsFunc(view.Items, func(r sourceRow) bool { return r.SourceID == "doc/z" }) {
		t.Errorf("the sources of the main environment hold doc/z")
	}
	env2, _ := readData[sourcesBody](t, d.s, d.otherEnv, "sources", dvRange)
	ids := harness.Pluck(env2.Items, func(r sourceRow) string { return r.SourceID })
	slices.Sort(ids)
	harness.Equal(t, "sources of the other environment", ids, []string{"doc/a", "doc/z"})
	harness.Get(t, d.s, d.main.cred, d.otherTenant.dataPath("sources", harness.Window)).RequireStatus(t, 404)
}

func (d *dataViews) sourcesWithoutIndex(t *testing.T) {
	a := account(t, "dv-src-source-reads")
	d.ingest(t, a, observedSource("doc/a", "insert", "08:00:00").hashed(hA1))
	view, _ := readData[sourcesBody](t, d.s, a, "sources", dvRange)
	harness.Equal(t, "observed", total(t, view, "observed"), 1)
	for _, name := range []string{"deletedStillIndexed", "indexBehind"} {
		assertUnavailable(t, "total "+name, view.Totals[name], "Index writes")
	}
	row := harness.First(t, view.Items, "the sources")
	assertUnavailable(t, "liveChunks", row.LiveChunks, "Index writes")
	assertUnavailable(t, "indexUpToDate", row.IndexUpToDate, "Index writes")
	assertUnavailable(t, "deletedStillIndexed", row.DeletedStillIndexed, "Index writes")
}

func (d *dataViews) sourcesWithoutSources(t *testing.T) {
	a := account(t, "dv-src-index-writes")
	d.ingest(t, a, observedIndex("c1", "insert", "08:00:00").declaring("doc/a", hA1, "t1"))
	view, _ := readData[sourcesBody](t, d.s, a, "sources", dvRange)
	harness.Equal(t, "items", view.Items, []sourceRow{})
	if view.NextCursor != nil {
		t.Errorf("nextCursor %q, want none", *view.NextCursor)
	}
	if len(view.Totals) == 0 {
		t.Error("the view has no totals")
	}
	for name, f := range view.Totals {
		assertUnavailable(t, "total "+name, f, "Source reads")
	}
}

func (d *dataViews) sourcesWithoutIndexHash(t *testing.T) {
	a := account(t, "dv-no-index-hash")
	d.ingest(t, a,
		observed{name: "kb-main", key: "c1", op: "insert", at: "08:00:00", sourceID: "doc/a", version: "v1", textHash: "t1"},
		observedSource("doc/a", "insert", "07:59:00").hashed(hA1))
	sources, _ := readData[sourcesBody](t, d.s, a, "sources", dvRange)
	behind := sources.Totals["indexBehind"]
	harness.Equal(t, "indexBehind", [2]any{behind.Status, harness.Deref(t, behind.Value, "indexBehind")}, [2]any{"available", 0})
	row := harness.First(t, sources.Items, "the sources")
	harness.Equal(t, "liveChunks", harness.Deref(t, row.LiveChunks.Value, "liveChunks"), 1)
	assertUnavailable(t, "indexUpToDate", row.IndexUpToDate, "ctxflow.source_hash")
	health, _ := readData[indexHealthBody](t, d.s, a, "index-health", dvRange)
	// The write declares a version and no hash, the read a hash and no version: the version read was not written. Nothing
	// is measured, and it is pending since its read on 2026-10-20 at 07:59:00.
	lag := harness.Deref(t, health.Lag.Value, "lag")
	assertNotMeasured(t, "lag.fromChange", lag.FromChange)
	assertNotMeasured(t, "lag.fromRead", lag.FromRead)
	harness.Equal(t, "lag.initialLoad", lag.InitialLoad, 0)
	harness.Equal(t, "lag.pending count", lag.Pending.Count, 1)
	harness.Equal(t, "lag.pending oldestAgeS", harness.Deref(t, lag.Pending.OldestAgeS, "oldestAgeS"), float64(40*3600+60))
}
