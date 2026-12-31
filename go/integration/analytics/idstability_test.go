//go:build integration

package analytics

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// ID stability of getIndexHealth: of the chunks of a source version re-ingested unchanged, how many kept their chunk
// id. Every case has its own tenant, and the range of every read is the two days of dvRange.

// Times of the writes: before the range, inside it (in order) and after it.
var (
	stBefore = dvBeforeDay + "T08:00:00Z"
	stFirst  = dvDay + "T08:00:00Z"
	stSecond = dvDay + "T09:00:00Z"
	stThird  = dvDay + "T10:00:00Z"
	stAfter  = harness.Day(-84) + "T08:00:00Z"

	dvBeforeDay = harness.Day(-88)
)

// stChunk is a chunk a write holds: its id in the store and a letter for its text (no letter: no text hash).
type stChunk struct{ id, text string }

// stWrite is one ingestion span that writes chunks.
type stWrite struct {
	// op is the ingest operation, upsert when empty.
	op, index, at string
	// run is the pipeline run; without it the run is the trace. trace is the label of the trace.
	run   string
	trace int
	// mode is ctxflow.id_mode; source, hash and version are the declared source, each left out when empty.
	mode, source, hash, version string
	chunks                      []stChunk
	failed                      bool
}

// span is the wire span of the write; label is its span id.
func (w stWrite) span(label int) harness.PipelineSpan {
	op, index := w.op, w.index
	if op == "" {
		op = "upsert"
	}
	if index == "" {
		index = "kb-main"
	}
	trace := w.trace
	if trace == 0 {
		trace = label
	}
	p := harness.PipelineSpan{
		Name: "ingest." + op, Service: index, Trace: trace, Span: label, At: w.at, Failed: w.failed,
		PipelineID: w.run, IDMode: w.mode, SourceID: w.source, SourceHash: w.hash, SourceVersion: w.version,
	}
	var hashes []string
	for _, c := range w.chunks {
		p.IDs = append(p.IDs, c.id)
		if c.text != "" {
			hashes = append(hashes, harness.HexHash(c.text))
		}
	}
	p.Hashes = hashes
	return p
}

// load is the write of the chunks of doc/a (hash and version v1, default ids) by the run at a time.
func load(run, at string, chunks ...stChunk) stWrite {
	return stWrite{run: run, at: at, mode: "default", source: "doc/a", hash: harness.HexHash("1"), version: "v1", chunks: chunks}
}

func (w stWrite) as(mode string) stWrite           { w.mode = mode; return w }
func (w stWrite) in(index string) stWrite          { w.index = index; return w }
func (w stWrite) fails() stWrite                   { w.failed = true; return w }
func (w stWrite) inTrace(trace int) stWrite        { w.trace = trace; return w }
func (w stWrite) of(source string) stWrite         { w.source = source; return w }
func (w stWrite) hashed(hash string) stWrite       { w.hash = hash; return w }
func (w stWrite) versioned(version string) stWrite { w.version = version; return w }
func (w stWrite) operation(op string) stWrite      { w.op = op; return w }

// noSource is the write with no declared source.
func (w stWrite) noSource() stWrite {
	w.source, w.hash, w.version = "", "", ""
	return w
}

// chunks of the fixtures: ids c1 to c4 with the texts a to d, and the same texts under new ids.
var (
	stKept    = []stChunk{{"c1", "a"}, {"c2", "b"}, {"c3", "c"}, {"c4", "d"}}
	stRenamed = []stChunk{{"n1", "a"}, {"n2", "b"}, {"n3", "c"}, {"n4", "d"}}
)

// stRatio is a row with a figure; a nil *stRatio is a row that is n/a.
type stRatio struct{ kept, of int }

// stCase is a set of writes, one request per group, and the figure they give.
type stCase struct {
	name     string
	requests [][]stWrite
	// rows is the figure of each id mode; nil when the whole figure is unavailable.
	rows map[string]*stRatio
	// reason, when not empty, is what the reason of an unavailable figure says.
	reason string
}

// defaultOnly and deterministicOnly are the rows when one of the two modes has data.
func defaultOnly(kept, of int) map[string]*stRatio {
	return map[string]*stRatio{"default": {kept, of}, "deterministic": nil}
}

func deterministicOnly(kept, of int) map[string]*stRatio {
	return map[string]*stRatio{"default": nil, "deterministic": {kept, of}}
}

// one is the requests of a case that sends everything at once.
func one(writes ...stWrite) [][]stWrite { return [][]stWrite{writes} }

func figureCases() []stCase {
	det := "deterministic"
	return []stCase{
		{name: "deterministic ids are 100 %", rows: deterministicOnly(4, 4), requests: one(
			load("r1", stFirst, stKept...).as(det), load("r2", stSecond, stKept...).as(det))},
		{name: "random ids are 0 %", rows: defaultOnly(0, 4), requests: one(
			load("r1", stFirst, stKept...), load("r2", stSecond, stRenamed...))},
		{name: "each mode has its own row", rows: map[string]*stRatio{"default": {0, 4}, det: {4, 4}}, requests: one(
			load("r1", stFirst, stKept...), load("r2", stSecond, stRenamed...),
			load("r1", stFirst, stKept...).as(det).in("faq"), load("r2", stSecond, stKept...).as(det).in("faq"))},
		{name: "writes with no id mode are the unknown row", rows: map[string]*stRatio{"default": nil, det: nil, "unknown": {4, 4}}, requests: one(
			load("r1", stFirst, stKept...).as(""), load("r2", stSecond, stKept...).as(""))},
		{name: "each run is compared with the one just before it", rows: defaultOnly(4, 8), requests: one(
			load("r1", stFirst, stKept...), load("r2", stSecond, stRenamed...), load("r3", stThird, stRenamed...))},
		{name: "the previous run may be before the range", rows: defaultOnly(4, 4), requests: one(
			load("r1", stBefore, stKept...), load("r2", stFirst, stKept...))},
		{name: "a partial re-ingestion does not lower the figure", rows: defaultOnly(2, 2), requests: one(
			load("r1", stFirst, stKept...), load("r2", stSecond, stKept[:2]...))},
		{name: "a text that does not appear again is not counted", rows: defaultOnly(1, 2), requests: one(
			load("r1", stFirst, stKept...), load("r2", stSecond, stChunk{"c1", "a"}, stChunk{"n2", "b"}, stChunk{"c3", "e"}))},
		{name: "the same hash is the same version under another label", rows: defaultOnly(4, 4), requests: one(
			load("r1", stFirst, stKept...), load("r2", stSecond, stKept...).versioned("v2"))},
		{name: "without hashes the version label decides", rows: defaultOnly(4, 4), requests: one(
			load("r1", stFirst, stKept...).hashed(""), load("r2", stSecond, stKept...).hashed(""))},
		{name: "with a hash on one side only the version label decides", rows: defaultOnly(4, 4), requests: one(
			load("r1", stFirst, stKept...).hashed(""), load("r2", stSecond, stKept...))},
	}
}

func runCases() []stCase {
	det := "deterministic"
	// The chunk span of the second run declares the source of every id its upserts write, before they write it.
	chunked := load("r2", dvDay+"T08:59:00Z", stKept[0], stKept[1], stKept[2], stChunk{"n4", "d"}).operation("chunk").as("")
	return []stCase{
		{name: "a run of several upserts and an upsert that names no source", rows: defaultOnly(3, 4), requests: one(
			load("r1", stFirst, stKept[:2]...), load("r1", stFirst, stKept[2:]...),
			chunked,
			load("r2", stSecond, stKept[0], stKept[1]).noSource(),
			load("r2", stSecond, stKept[0], stKept[2], stChunk{"n4", "d"}).noSource())},
		{name: "without a pipeline id the upserts of one trace are one run", rows: defaultOnly(4, 4), requests: one(
			load("", stFirst, stKept[:2]...).inTrace(901), load("", stFirst, stKept[2:]...).inTrace(901),
			load("", stSecond, stKept...).inTrace(902))},
		{name: "a pair whose id mode changed does not count", rows: deterministicOnly(4, 4), requests: one(
			load("r1", stFirst, stKept...), load("r2", stSecond, stRenamed...).as(det),
			load("r3", stThird, stRenamed...).as(det))},
		{name: "a resent span is not counted twice", rows: defaultOnly(1, 2), requests: [][]stWrite{
			{load("r1", stFirst, stKept...)},
			{load("r2", stSecond, stChunk{"c1", "a"}, stChunk{"n2", "b"})},
		}},
		{name: "a failed run is not a run", rows: defaultOnly(4, 4), requests: one(
			load("r1", stFirst, stKept...), load("r2", stSecond, stRenamed...).fails(), load("r3", stThird, stKept...))},
		{name: "a failed upsert adds nothing to its run", rows: defaultOnly(2, 2), requests: one(
			load("r1", stFirst, stKept...), load("r2", stSecond, stKept[:2]...),
			load("r2", stSecond, stRenamed[2:]...).fails())},
	}
}

func unavailableCases() []stCase {
	return []stCase{
		{name: "one run only", requests: one(load("r1", stFirst, stKept...))},
		{name: "the source changed", requests: one(
			load("r1", stFirst, stKept...), load("r2", stSecond, stKept...).hashed(harness.HexHash("2")).versioned("v2"))},
		{name: "another version label and no hash", requests: one(
			load("r1", stFirst, stKept...).hashed(""), load("r2", stSecond, stKept...).hashed("").versioned("v2"))},
		{name: "another source", requests: one(
			load("r1", stFirst, stKept...), load("r2", stSecond, stKept...).of("doc/b"))},
		{name: "another index", requests: one(
			load("r1", stFirst, stKept...), load("r2", stSecond, stKept...).in("faq"))},
		{name: "both runs before the range", requests: one(
			load("r1", stBefore, stKept...), load("r2", stBefore, stKept...))},
		{name: "the second run after the range", requests: one(
			load("r1", stFirst, stKept...), load("r2", stAfter, stKept...))},
		{name: "chunks without text hashes", reason: "text hash", requests: one(
			load("r1", stFirst, stChunk{id: "c1"}, stChunk{id: "c2"}), load("r2", stSecond, stChunk{id: "c1"}, stChunk{id: "c2"}))},
	}
}

func TestIndexHealthIDStability(t *testing.T) {
	t.Parallel()
	s := harness.StartServer(t)
	for i, c := range slices.Concat(figureCases(), runCases(), unavailableCases()) {
		t.Run(c.name, func(t *testing.T) {
			a := account(t, "id-stability-"+strconv.Itoa(i))
			c.send(t, s, a)
			c.check(t, s, a)
		})
	}
}

// send posts the requests of the case, and every one of them again when the case sends more than one (a resend).
func (c stCase) send(t *testing.T, s *harness.Server, a dataAccount) {
	t.Helper()
	label := 0
	var bodies []map[string]any
	for _, writes := range c.requests {
		spans := make([]harness.PipelineSpan, len(writes))
		for i, w := range writes {
			label++
			spans[i] = w.span(label)
		}
		bodies = append(bodies, harness.PipelineBody(spans...))
	}
	if len(bodies) > 1 {
		bodies = append(bodies, bodies...)
	}
	harness.IngestAll(t, s, a.tenant.Secret, bodies...)
}

// stRow is a row of the figure.
type stRow struct {
	IDMode    string                `json:"idMode"`
	Stability figureOf[ratioFigure] `json:"stability"`
}

func (c stCase) check(t *testing.T, s *harness.Server, a dataAccount) {
	t.Helper()
	view, _ := readData[struct {
		IDStability figureOf[[]stRow] `json:"idStability"`
	}](t, s, a, "index-health", dvRange)
	figure := view.IDStability
	if c.rows == nil {
		assertUnavailable(t, "idStability", figure, "")
		reason := strings.ToLower(harness.Deref(t, figure.Reason, "idStability reason"))
		if reason == "" || !strings.Contains(reason, c.reason) {
			t.Errorf("idStability reason %q, want one that says %q", reason, c.reason)
		}
		return
	}
	harness.Equal(t, "idStability status", figure.Status, "available")
	rows := harness.Deref(t, figure.Value, "idStability value")
	got := map[string]*stRatio{}
	for _, row := range rows {
		got[row.IDMode] = row.ratio(t)
	}
	harness.Equal(t, "rows", len(rows), len(c.rows))
	harness.Equal(t, "figure of each id mode", got, c.rows)
}

// ratio is the figure of the row, or nil for a row that is n/a, which must say why.
func (r stRow) ratio(t *testing.T) *stRatio {
	t.Helper()
	v := r.Stability.Value
	if v == nil {
		assertUnavailable(t, r.IDMode, r.Stability, "")
		if harness.Deref(t, r.Stability.Reason, r.IDMode+" reason") == "" {
			t.Errorf("%s: n/a with an empty reason", r.IDMode)
		}
		return nil
	}
	harness.Equal(t, r.IDMode+" status", r.Stability.Status, "available")
	harness.Equal(t, r.IDMode+" ratio", v.Ratio, float64(v.Numerator)/float64(v.Denominator))
	return &stRatio{v.Numerator, v.Denominator}
}
