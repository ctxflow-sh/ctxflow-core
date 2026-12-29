//go:build integration

package analytics

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// Index lag (getIndexHealth.lag and getEnvironmentHealth.indexLag): how long a change of a source took to reach the
// index. Every time is on dvDay (UTC) unless it is written in full, and both operations are read over dvRange, so the
// age of a pending version is counted to dvTo.

// lagStats is one of the two measurements of the lag.
type lagStats struct {
	MedianSeconds *float64 `json:"medianSeconds"`
	P95Seconds    *float64 `json:"p95Seconds"`
	MaxS          *float64 `json:"maxS"`
	Measured      int      `json:"measured"`
}

// lagFigure is the value of the index lag.
type lagFigure struct {
	FromChange  figureOf[lagStats] `json:"fromChange"`
	FromRead    figureOf[lagStats] `json:"fromRead"`
	InitialLoad int                `json:"initialLoad"`
	Pending     struct {
		Count      int      `json:"count"`
		OldestAgeS *float64 `json:"oldestAgeS"`
	} `json:"pending"`
}

// assertNotMeasured fails unless the measurement is unavailable and says why, in words that are not API field names.
func assertNotMeasured(t *testing.T, what string, f figureOf[lagStats]) {
	t.Helper()
	assertUnavailable(t, what, f, "")
	if f.Reason == nil || *f.Reason == "" {
		t.Errorf("%s: unavailable with no reason", what)
		return
	}
	for _, field := range []string{"initialLoad", "fromRead", "fromChange", "indexLag", "oldestAgeS", "medianSeconds", "p95Seconds", "maxS"} {
		if strings.Contains(*f.Reason, field) {
			t.Errorf("%s: reason %q holds the API field name %s", what, *f.Reason, field)
		}
	}
}

// reasonWant is what the reason of an unavailable measurement says for the changes of a case; the zero value asks
// nothing more than assertNotMeasured.
type reasonWant struct {
	// says are words the reason holds and never words it must not hold, both compared in lower case.
	says, never string
	// unlocked: unlockedBy tells what to add.
	unlocked bool
}

// The reasons of the changes that cannot be measured.
var (
	// noChangeTime: the change time is what is missing.
	noChangeTime = reasonWant{says: "ctxflow.source_modified_at", unlocked: true}
	// initialLoadOnly: every change that could be measured is the initial load.
	initialLoadOnly = reasonWant{says: "initial load"}
	// noParse: no parse read the versions written.
	noParse = reasonWant{says: "ingest.parse"}
	// timedAndUnread: one change says when its source changed and no parse read the other, so a reason that is true
	// for both speaks of the parse.
	timedAndUnread = reasonWant{says: "parse", never: "initial load"}
)

// check compares the reason and unlockedBy of an unavailable measurement with what is wanted.
func (w reasonWant) check(t *testing.T, what string, f figureOf[lagStats]) {
	t.Helper()
	reason := ""
	if f.Reason != nil {
		reason = strings.ToLower(*f.Reason)
	}
	if !strings.Contains(reason, w.says) {
		t.Errorf("%s: reason %q does not say %q", what, reason, w.says)
	}
	if w.never != "" && strings.Contains(reason, w.never) {
		t.Errorf("%s: reason %q says %q", what, reason, w.never)
	}
	if w.unlocked && f.UnlockedBy == nil {
		t.Errorf("%s: unlockedBy is null", what)
	}
}

// clock is a time of dvDay in RFC 3339.
func clock(of string) string { return dvDay + "T" + of + "Z" }

// sourceVersion is the version of a document: its source, hash and version label, each left out when empty.
type sourceVersion struct{ source, hash, label string }

// docVersion is the version of doc with the hash of a letter.
func docVersion(doc, hash string) sourceVersion {
	return sourceVersion{source: doc, hash: harness.HexHash(hash)}
}

func (v sourceVersion) span(name, service, when string) harness.PipelineSpan {
	return harness.PipelineSpan{Name: name, Service: service, At: when, SourceID: v.source, SourceHash: v.hash, SourceVersion: v.label}
}

// parsed is the read of the version at a time (the span starts and ends there), modified when the source says so.
func (v sourceVersion) parsed(when string, modified ...string) harness.PipelineSpan {
	p := v.span("ingest.parse", "kb-git", when)
	p.Instant = harness.Nano(when, 0)
	if len(modified) > 0 {
		p.SourceModifiedAt = modified[0]
	}
	return p
}

// written is an index write of the version into index that ends at a time, with one chunk.
func (v sourceVersion) written(index, when string) harness.PipelineSpan {
	p := v.span("ingest.upsert", index, when)
	p.IDs = []string{v.source + "#1"}
	return p
}

// chunked is the chunking of the version by the pipeline run r1.
func (v sourceVersion) chunked(when string) harness.PipelineSpan {
	p := v.span("ingest.chunk", "kb-main", when)
	p.PipelineID, p.IDs = "r1", []string{v.source + "#1"}
	return p
}

// unnamedWrite is an index write of chunk ids by a run, with no declared source.
func unnamedWrite(run, when string, ids ...string) harness.PipelineSpan {
	return harness.PipelineSpan{Name: "ingest.upsert", Service: "kb-main", At: when, PipelineID: run, IDs: ids}
}

func failed(p harness.PipelineSpan) harness.PipelineSpan { p.Failed = true; return p }

// seedWrite is the first write of an index, at 01:00:00, of a document that is never read: it is no change.
func seedWrite(index string) harness.PipelineSpan {
	return docVersion("doc/seed", "0").written(index, clock("01:00:00"))
}

// wantStats is a measurement; nil is one that measured nothing.
type wantStats struct {
	median, p95, maximum float64
	measured             int
}

// only is a measurement of one change of seconds.
func only(seconds float64) *wantStats { return &wantStats{seconds, seconds, seconds, 1} }

// wantLag is the figure of a case; oldestAgeS counts when pending is above 0.
type wantLag struct {
	fromChange, fromRead *wantStats
	initialLoad, pending int
	oldestAgeS           float64
	// changeReason and readReason are for the measurement that is nil above.
	changeReason, readReason reasonWant
}

// lagCase is the requests of a case, sent in order, and the figure they give.
type lagCase struct {
	name     string
	requests [][]harness.PipelineSpan
	want     wantLag
}

func sent(spans ...harness.PipelineSpan) [][]harness.PipelineSpan {
	return [][]harness.PipelineSpan{spans}
}

// The age at dvTo of a version read on dvDay at 08:00:00.
const ageSinceEight = 40 * 3600

func referenceTimeCases() []lagCase {
	a, b, c := docVersion("doc/a", "a"), docVersion("doc/b", "b"), docVersion("doc/c", "c")
	seed := seedWrite("kb-main")
	change := []harness.PipelineSpan{seed}
	// Five changes with a source change time (10, 20, 30, 90 and 90 s) and three without one (40 s each).
	for i, seconds := range []int{10, 20, 30, 90, 90, 40, 40, 40} {
		v := docVersion("doc/"+strconv.Itoa(i), "a")
		start := []string{}
		if i < 5 {
			start = []string{clock("08:00:00")}
		}
		wrote := clock("08:0" + strconv.Itoa(seconds/60) + ":" + strconv.Itoa(100 + seconds%60)[1:])
		change = append(change, v.parsed(clock("08:00:00"), start...), v.written("kb-main", wrote))
	}
	return []lagCase{
		{name: "the source change time, with its offset, is the reference", want: wantLag{fromChange: only(600), readReason: timedAndUnread}, requests: sent(
			seed, a.parsed(clock("08:05:00"), dvDay+"T10:00:00+02:00"), a.written("kb-main", clock("08:10:00")))},
		{name: "without it the first read of the version is", want: wantLag{fromRead: only(3600), changeReason: noChangeTime}, requests: sent(
			a.parsed(clock("08:00:00")), a.parsed(clock("08:30:00")), a.written("kb-main", clock("09:00:00")))},
		{name: "the two are measured apart", requests: sent(change...), want: wantLag{
			fromChange: &wantStats{30, 90, 90, 5}, fromRead: &wantStats{40, 40, 40, 3},
		}},
		{name: "a change before the first write of its index is initial load", want: wantLag{initialLoad: 1, fromChange: only(1800)}, requests: sent(
			b.written("kb-main", clock("08:00:00")),
			a.parsed(clock("08:30:00"), clock("07:00:00")), a.written("kb-main", clock("09:00:00")),
			c.parsed(clock("08:30:00"), clock("08:30:00")), c.written("kb-main", clock("09:00:00")))},
		{name: "the first write is that of the index of the change", want: wantLag{initialLoad: 1, changeReason: initialLoadOnly}, requests: sent(
			seed, a.parsed(clock("08:30:00"), clock("08:00:00")), a.written("faq", clock("09:00:00")))},
		{
			name: "versions written that no parse read are not measured", requests: sent(seed, b.parsed(clock("08:00:00"))),
			want: wantLag{pending: 1, oldestAgeS: ageSinceEight, changeReason: noParse, readReason: noParse},
		},
		{name: "a negative time from the change is not measured", want: wantLag{}, requests: sent(
			seed, a.parsed(clock("08:00:00"), clock("09:00:00")), a.written("kb-main", clock("08:30:00")))},
		{name: "a negative time from the read is not measured", want: wantLag{}, requests: sent(
			seed, a.parsed(clock("09:00:00")), a.written("kb-main", clock("08:00:00")))},
	}
}

func versionCases() []lagCase {
	a := docVersion("doc/a", "a")
	seed := seedWrite("kb-main")
	// Three versions of a document, written 60, 120 and 120 s after their reads.
	threeChanges := func(versions [3]sourceVersion) []harness.PipelineSpan {
		spans := []harness.PipelineSpan{seed}
		for i, v := range versions {
			hour := "0" + strconv.Itoa(7+i)
			written := hour + ":02:00"
			if i == 0 {
				written = hour + ":01:00"
			}
			spans = append(spans, v.parsed(clock(hour+":00:00")), v.written("kb-main", clock(written)))
		}
		return spans
	}
	label := func(l string) sourceVersion { return sourceVersion{source: "doc/a", label: l} }
	relabelled := func(l string) sourceVersion { v := a; v.label = l; return v }
	changes := wantLag{fromRead: &wantStats{120, 120, 120, 3}}
	return []lagCase{
		{name: "each new hash is a change", want: changes, requests: sent(threeChanges(
			[3]sourceVersion{a, docVersion("doc/a", "b"), docVersion("doc/a", "c")})...)},
		{name: "without hashes each new version label is a change", want: changes, requests: sent(threeChanges(
			[3]sourceVersion{label("v1"), label("v2"), label("v3")})...)},
		{name: "a new label with the same hash is no change", want: wantLag{fromRead: only(600)}, requests: sent(
			seed, relabelled("v1").parsed(clock("08:00:00")), relabelled("v1").written("kb-main", clock("08:10:00")),
			relabelled("v2").parsed(clock("09:00:00")), relabelled("v2").written("kb-main", clock("09:30:00")))},
		{name: "a change is counted in each index it reaches", want: wantLag{fromRead: &wantStats{180, 180, 180, 3}}, requests: sent(
			seed, seedWrite("faq"), seedWrite("wiki"), a.parsed(clock("08:00:00")), a.written("kb-main", clock("08:01:00")),
			a.written("faq", clock("08:03:00")), a.written("wiki", clock("08:03:00")))},
		{name: "a second write of a version does not change its lag", want: wantLag{fromRead: only(600)}, requests: sent(
			seed, a.parsed(clock("08:00:00")), a.written("kb-main", clock("08:10:00")), a.written("kb-main", clock("09:00:00")))},
	}
}

func writeCases() []lagCase {
	a, b := docVersion("doc/a", "a"), docVersion("doc/b", "b")
	seed := seedWrite("kb-main")
	read := a.parsed(clock("08:00:00"))
	pending := wantLag{pending: 1, oldestAgeS: ageSinceEight}
	noIDs := a.written("kb-main", clock("08:10:00"))
	noIDs.IDs = nil
	// The chunk span of a run declares no source.
	anonymous := sourceVersion{}.chunked(clock("08:05:00"))
	anonymous.IDs = []string{"doc/a#1"}
	return []lagCase{
		{name: "versions read and not written are pending, each once", want: wantLag{fromRead: only(60), pending: 2, oldestAgeS: ageSinceEight}, requests: sent(
			seed, read, a.parsed(clock("09:00:00")), b.parsed(clock("10:00:00")),
			docVersion("doc/c", "c").parsed(clock("08:00:00")), docVersion("doc/c", "c").written("kb-main", clock("08:01:00")))},
		{
			name: "a version read before the range and again in it is pending since its first read", requests: sent(
				seed, b.parsed(dvBeforeDay+"T08:00:00Z"), b.parsed(clock("08:00:00"))),
			want: wantLag{pending: 1, oldestAgeS: ageSinceEight + 24*3600},
		},
		{name: "a failed write is not a write", want: pending, requests: sent(
			seed, read, failed(a.written("kb-main", clock("08:10:00"))))},
		{name: "the first correct write counts after a failed one", want: wantLag{fromRead: only(1200)}, requests: sent(
			seed, read, failed(a.written("kb-main", clock("08:10:00"))), a.written("kb-main", clock("08:20:00")))},
		{name: "a write that names its source and no chunk ids", want: wantLag{fromRead: only(600)}, requests: sent(seed, read, noIDs)},
		{name: "a write with no source takes the one of its run's chunk span", want: wantLag{fromRead: only(600)}, requests: sent(
			seed, read, a.chunked(clock("08:05:00")), unnamedWrite("r1", clock("08:10:00"), "doc/a#1"))},
		{name: "a chunk span with no source declares nothing", want: pending, requests: sent(
			seed, read, anonymous, unnamedWrite("r1", clock("08:10:00"), "doc/a#1"))},
		// doc/a is declared by the run r1 before the write of r2; doc/b only after its write, so it stays pending.
		{
			name: "a declaration of any run gives the source to a later write, not to an earlier one", requests: sent(
				seed, read, a.chunked(clock("08:05:00")), unnamedWrite("r2", clock("08:10:00"), "doc/a#1"),
				b.parsed(clock("08:00:00")), unnamedWrite("r2", clock("08:10:00"), "doc/b#1"), b.chunked(clock("08:20:00"))),
			want: wantLag{fromRead: only(600), pending: 1, oldestAgeS: ageSinceEight},
		},
		{name: "a chunk span does not declare the chunks it does not name", want: pending, requests: sent(
			seed, read, a.chunked(clock("08:05:00")), unnamedWrite("r1", clock("08:10:00"), "other#1"))},
		{name: "a change outside the range is not counted", want: wantLag{fromRead: only(600)}, requests: sent(
			seed, read, a.written("kb-main", clock("08:10:00")),
			b.parsed(dvBeforeDay+"T08:00:00Z"), b.written("kb-main", dvBeforeDay+"T09:00:00Z"),
			docVersion("doc/c", "c").parsed(stAfter), docVersion("doc/d", "d").parsed(stAfter),
			docVersion("doc/d", "d").written("kb-main", stAfter))},
	}
}

// labelled gives each span of the requests the trace of its run and a span id by its place in the first request, so that
// a later request with the same place sends the span again.
func labelled(requests [][]harness.PipelineSpan) []map[string]any {
	bodies := make([]map[string]any, len(requests))
	for i, spans := range requests {
		traces := map[string]int{}
		for j := range spans {
			trace := j + 1
			if run := spans[j].PipelineID; run != "" {
				if traces[run] == 0 {
					traces[run] = trace
				}
				trace = traces[run]
			}
			spans[j].Trace, spans[j].Span = trace, j+1
		}
		bodies[i] = harness.PipelineBody(spans...)
	}
	return bodies
}

func resendCases() []lagCase {
	a := docVersion("doc/a", "a")
	version := func(modified, written string) []harness.PipelineSpan {
		return []harness.PipelineSpan{seedWrite("kb-main"), a.parsed(clock("08:00:00"), clock(modified)), a.written("kb-main", clock(written))}
	}
	return []lagCase{
		{name: "a span sent again counts once", want: wantLag{fromChange: only(600)}, requests: [][]harness.PipelineSpan{
			version("08:00:00", "08:10:00"), version("08:00:00", "08:10:00"),
		}},
		{name: "the newest version of a span sent again counts", want: wantLag{fromChange: only(3000)}, requests: [][]harness.PipelineSpan{
			version("08:00:00", "08:10:00"), version("07:30:00", "08:20:00"),
		}},
	}
}

type indexLagSuite struct{ s *harness.Server }

// read returns the lag of both operations for the account.
func (f indexLagSuite) read(t *testing.T, a dataAccount) map[string]figureOf[lagFigure] {
	t.Helper()
	index, _ := readData[indexHealthBody](t, f.s, a, "index-health", dvRange)
	environment := harness.OK[struct {
		IndexLag figureOf[lagFigure] `json:"indexLag"`
	}](t, harness.Get(t, f.s, a.cred, a.tenant.API()+"/health?"+dvRange))
	return map[string]figureOf[lagFigure]{"getIndexHealth.lag": index.Lag, "getEnvironmentHealth.indexLag": environment.IndexLag}
}

func (f indexLagSuite) check(t *testing.T, a dataAccount, want wantLag) {
	t.Helper()
	for operation, figure := range f.read(t, a) {
		lag := harness.Deref(t, figure.Value, operation)
		assertStats(t, operation+" fromChange", lag.FromChange, want.fromChange, want.changeReason)
		assertStats(t, operation+" fromRead", lag.FromRead, want.fromRead, want.readReason)
		harness.Equal(t, operation+" initialLoad", lag.InitialLoad, want.initialLoad)
		harness.Equal(t, operation+" pending count", lag.Pending.Count, want.pending)
		if want.pending > 0 {
			harness.Equal(t, operation+" pending oldestAgeS", harness.Deref(t, lag.Pending.OldestAgeS, "oldestAgeS"), want.oldestAgeS)
		} else if lag.Pending.OldestAgeS != nil {
			t.Errorf("%s: oldestAgeS %v with nothing pending", operation, *lag.Pending.OldestAgeS)
		}
	}
}

// assertStats compares a measurement with the wanted one.
func assertStats(t *testing.T, what string, f figureOf[lagStats], want *wantStats, reason reasonWant) {
	t.Helper()
	if want == nil {
		assertNotMeasured(t, what, f)
		reason.check(t, what, f)
		return
	}
	if f.Value == nil {
		t.Errorf("%s: %s with no value, want %+v", what, f.Status, *want)
		return
	}
	v := *f.Value
	got := wantStats{
		harness.Deref(t, v.MedianSeconds, what+" median"), harness.Deref(t, v.P95Seconds, what+" p95"),
		harness.Deref(t, v.MaxS, what+" max"), v.Measured,
	}
	harness.Equal(t, what+" median, p95, max, measured", got, *want)
}

// isolated: writes and reads of the same documents in another environment and another organization change nothing.
func (f indexLagSuite) isolated(t *testing.T) {
	a, b := docVersion("doc/a", "a"), docVersion("doc/b", "b")
	main := account(t, "lag-main")
	harness.IngestAll(t, f.s, main.tenant.Secret, labelled(sent(
		seedWrite("kb-main"), a.parsed(clock("08:00:00")), b.parsed(clock("08:00:00")), b.written("kb-main", clock("08:10:00"))))...)
	noise := sent(a.written("kb-main", clock("08:01:00")), b.parsed(clock("07:00:00"), clock("06:00:00")),
		b.written("kb-main", clock("08:02:00")), docVersion("doc/c", "c").parsed(clock("07:00:00")))
	otherEnvironment := harness.SeedEnvironment(t, main.tenant, "lag-env")
	harness.IngestAll(t, f.s, otherEnvironment.Secret, labelled(noise)...)
	harness.IngestAll(t, f.s, account(t, "lag-other").tenant.Secret, labelled(noise)...)
	f.check(t, main, wantLag{fromRead: only(600), pending: 1, oldestAgeS: ageSinceEight})
}

// withoutIngestion: an environment with a turn and no ingestion span has no lag at all.
func (f indexLagSuite) withoutIngestion(t *testing.T) {
	a := account(t, "lag-none")
	harness.IngestOK(t, f.s, a.tenant.Secret, harness.ChunkReadBody("1", clock("08:00:00"), []string{"c1"}, []string{""}))
	for operation, figure := range f.read(t, a) {
		assertUnavailable(t, operation, figure, "")
		if harness.Deref(t, figure.Reason, operation+" reason") == "" {
			t.Errorf("%s: unavailable with an empty reason", operation)
		}
	}
}

func TestIndexLag(t *testing.T) {
	t.Parallel()
	f := indexLagSuite{harness.StartServer(t)}
	cases := [][]lagCase{referenceTimeCases(), versionCases(), writeCases(), resendCases()}
	for i, c := range slices.Concat(cases...) {
		t.Run(c.name, func(t *testing.T) {
			a := account(t, "index-lag-"+strconv.Itoa(i))
			harness.IngestAll(t, f.s, a.tenant.Secret, labelled(c.requests)...)
			f.check(t, a, c.want)
		})
	}
	t.Run("another environment or organization changes nothing", f.isolated)
	t.Run("is unavailable with no ingestion span", f.withoutIngestion)
}
