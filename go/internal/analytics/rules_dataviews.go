package analytics

import (
	"maps"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

const (
	dayMillis = int64(24 * time.Hour / time.Millisecond)
	// maxSeriesDays is the longest series the index health draws (one bar per day).
	maxSeriesDays = 366
	// maxWindow is the longest window an aggregate takes.
	maxWindow = 30 * 24 * time.Hour
)

// unavailability is the reason a figure is unavailable and what unlocks it.
type unavailability struct {
	reason     string
	unlockedBy *string
	docsPath   *string
}

// missingWhy is the reason and unlock of a figure that needs signals the environment lacks; nil when none is missing.
func missingWhy(signals []Signal, present map[Signal]bool) *unavailability {
	m := missing(signals, present)
	if len(m) == 0 {
		return nil
	}
	var docs *string
	if m[0] == SignalIndexWrites || m[0] == SignalSourceReads {
		docs = signalGuidePath(m[0])
	}
	return &unavailability{reason: missingSignalsReason(m), unlockedBy: new(missingSignalsUnlockedBy(m)), docsPath: docs}
}

// na is the unavailable figure of an unavailability.
func na[T any](w unavailability) Figure[T] { return unavailable[T](w.reason, w.unlockedBy, w.docsPath) }

// documentSignals are the signals as the document views read them: the source reads signal counts only when a document
// event exists (a source read or a document delete), or when it is there and no record write is.
func documentSignals(present map[Signal]bool, hasDocument, hasRecord bool) map[Signal]bool {
	out := make(map[Signal]bool, len(present))
	maps.Copy(out, present)
	out[SignalSourceReads] = hasDocument || (present[SignalSourceReads] && !hasRecord)
	return out
}

const (
	observerNotRead = "Computed from the polls of an observer, which no instrumentation sends today: the figure is not read from the spans."
	pipelineLag     = "Not measured from the pipeline: it reads a source when it runs, not when the source changed, so a lag would only show the run time. Never approximated."
)

// lagFigure is the lag figure of the signals present: it needs index writes and source reads and is never measured from spans.
func lagFigure(present map[Signal]bool, pipeline bool) Figure[LagStats] {
	if noIndex := missingWhy([]Signal{SignalIndexWrites}, present); noIndex != nil {
		if both := missingWhy([]Signal{SignalIndexWrites, SignalSourceReads}, present); both != nil {
			return na[LagStats](*both)
		}
		return na[LagStats](*noIndex)
	}
	if noSource := missingWhy([]Signal{SignalSourceReads}, present); noSource != nil {
		return na[LagStats](*noSource)
	}
	if pipeline {
		return unavailable[LagStats](pipelineLag, nil, nil)
	}
	return unavailable[LagStats](observerNotRead, &contentHashUnlock, signalGuidePath(SignalSourceReads))
}

// idStabilityFigure is the ID stability: it needs the history of each chunk of an observer, which is not read from the spans.
func idStabilityFigure() Figure[[]IDStabilityRow] {
	return unavailable[[]IDStabilityRow](observerNotRead, &contentHashUnlock, signalGuidePath(SignalIndexWrites))
}

// coverageSection is the declared-source coverage per index and in total.
func coverageSection(rows []coverageRow) CoverageSection {
	indexes := make([]IndexCoverage, len(rows))
	live, covered := 0, 0
	for i, r := range rows {
		indexes[i] = IndexCoverage{IndexName: r.IndexName, Level: r.Level, LiveChunks: r.Live, Coverage: available(ratioOf(r.Covered, r.Live))}
		live += r.Live
		covered += r.Covered
	}
	if len(rows) == 0 {
		return CoverageSection{Indexes: indexes, Total: unavailable[Ratio]("No live chunks at the end of this range.", nil, nil)}
	}
	return CoverageSection{Indexes: indexes, Total: available(ratioOf(covered, live))}
}

// seriesWindow is the window of the daily series: the range, capped at its last 366 days.
func seriesWindow(from, to time.Time) (start, end time.Time, capped bool) {
	earliest := to.Add(-maxSeriesDays * 24 * time.Hour)
	if from.Before(earliest) {
		return earliest, to, true
	}
	return from, to, false
}

// dailyFigure is the changes per UTC day over [from, to): a day with no event is a day of zeros.
func dailyFigure(rows []dailyRow, from, to time.Time, capped bool) Figure[DailyChanges] {
	if len(rows) == 0 {
		return unavailable[DailyChanges]("No index events in this range.", nil, nil)
	}
	byDay := make(map[string]dailyRow, len(rows))
	for _, r := range rows {
		byDay[r.Day] = r
	}
	days := []DailyChange{}
	total, peak := 0, 0
	for t := from.UnixMilli() / dayMillis * dayMillis; t < to.UnixMilli(); t += dayMillis {
		day := time.UnixMilli(t).UTC().Format("2006-01-02")
		r := byDay[day]
		sum := r.Inserts + r.Updates + r.Deletes
		days = append(days, DailyChange{Day: day, Inserts: r.Inserts, Updates: r.Updates, Deletes: r.Deletes, Total: sum, Baselines: r.Baseline})
		total += sum
		peak = max(peak, sum)
	}
	label := ""
	if capped {
		label = "Last 366 days (the series is capped)"
	}
	return available(DailyChanges{Range: appliedRange(&from, &to, capped, label), Total: total, Peak: peak, Days: days})
}

const (
	needsContentHashUpToDate = "Needs a hash of the source: a version alone (an ETag or mtime) cannot be compared with the content the index has."
	noHashUpToDate           = "The ingestion sent neither a source hash nor an explicit source version: the chunks and the source carry nothing to compare."
	hashUnlock               = "ctxflow.source_hash on the source reads and the chunks of the ingestion, or an explicit source version (CTXFLOW_SOURCE_VERSION)"
	indexNoHash              = "Needs ctxflow.source_hash on the chunks: the chunks of this source carry no hash to compare with the source."
)

// upToDateFigure is "index up to date" of a row: n/a without index writes, n/a when a hash is missing on either side.
func upToDateFigure(upToDate *bool, whyUnknown *string, noIndex *unavailability) Figure[bool] {
	if noIndex != nil {
		return na[bool](*noIndex)
	}
	if upToDate != nil {
		return available(*upToDate)
	}
	if whyUnknown != nil {
		switch *whyUnknown {
		case "pipeline_no_hash":
			h := hashUnlock
			return unavailable[bool](noHashUpToDate, &h, signalGuidePath(SignalSourceReads))
		case "index_no_hash":
			return unavailable[bool](indexNoHash, &contentHashUnlock, signalGuidePath(SignalIndexWrites))
		}
	}
	return unavailable[bool](needsContentHashUpToDate, &contentHashUnlock, signalGuidePath(SignalSourceReads))
}

// versionKey is the key of the version an event names: its declared version, else its hash; nil when neither.
func versionKey(version, hash *string) *string {
	if version != nil && *version != "" && *version != "unversioned" {
		return version
	}
	if hash != nil && *hash != "" {
		return hash
	}
	return nil
}

type deliveredBucket struct {
	label    string
	min, max int
}

// deliveredBuckets are the buckets of chunks per turn, in display order, with their inclusive bounds (max < 0: open).
var deliveredBuckets = []deliveredBucket{{"0", 0, 0}, {"1", 1, 1}, {"2-3", 2, 3}, {"4-6", 4, 6}, {"7+", 7, -1}}

// deliveredContent is the figure of the context delivered view.
func deliveredContent(t deliveredTotals, docs []deliveredDoc) DeliveredContent {
	c := DeliveredContent{Chunks: t.Chunks, Turns: t.Turns}
	if t.Turns != 0 {
		per := float64(t.Chunks) / float64(t.Turns)
		c.PerTurn = &per
	}
	c.Distribution = make([]DeliveredBucket, len(deliveredBuckets))
	for i, b := range deliveredBuckets {
		n := 0
		if i < len(t.Buckets) {
			n = t.Buckets[i]
		}
		c.Distribution[i] = DeliveredBucket{Label: b.label, Turns: n}
	}
	c.TopDocuments = make([]DeliveredDocument, len(docs))
	for i, d := range docs {
		c.TopDocuments[i] = DeliveredDocument{SourceID: d.SourceID, SourceTitle: d.Title, Delivered: d.Delivered, Turns: d.Turns}
	}
	return c
}

// ratioOrNull is a count over a denominator that may be 0: nil then, never a fake 0 or 100 %.
func ratioOrNull(numerator, denominator int) *Ratio {
	if denominator == 0 {
		return nil
	}
	r := ratioOf(numerator, denominator)
	return &r
}

// fullRatio is true for a missing ratio or one at 100 %.
func fullRatio(r *Ratio) bool { return r == nil || r.Numerator == r.Denominator }

const (
	noLiveChunks       = "No live chunks in the index for this range."
	zeroMatch          = "Retrieved ids do not match the index chunk ids: the retriever does not return the chunk_id. Every chunk would look never retrieved."
	zeroMatchUnlock    = "Retriever spans whose document.id is the index chunk_id (ctxflow-otel retriever spans)"
	neverPartialReason = "Some retrieved ids are not chunk ids of the index, or some retrievals carry no ids: chunks that were retrieved may be listed here."
)

// parseISO reads an ISO 8601 time the repo returns; it is the zero time when it cannot (never for what the SQL writes).
func parseISO(s string) time.Time {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}
	}
	return t
}

// isKey is true for a 32-character lowercase hex key (an md5).
func isKey(v any) (string, bool) {
	s, ok := v.(string)
	if !ok || len(s) != 32 {
		return "", false
	}
	for _, c := range s {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return "", false
		}
	}
	return s, true
}

// maxTime is the later of two instants.
func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

// nextOffsetCursor is the cursor of the next offset page when the query fetched more than limit rows; else nil.
func nextOffsetCursor(fetched, limit, offset int, asOf time.Time) *string {
	if fetched <= limit {
		return nil
	}
	return new(encodeCursor(offset+limit, asOf.UnixMilli()))
}

// sourceRows are the rows of a page of sources with their titles and version facts.
func sourceRows(page []sourceRow, series map[string]map[string]VersionFacts, titles map[string]string, noIndex *unavailability) []SourceRow {
	items := make([]SourceRow, len(page))
	for i, r := range page {
		row := SourceRow{
			SourceName: r.SourceName, SourceID: r.SourceID, Version: r.Version, Hash: r.Hash, Level: r.Level, Op: r.Op,
			LastChangedAt: r.LastChangedAt, FirstObserved: r.FirstObserved,
			IndexUpToDate: upToDateFigure(r.UpToDate, r.UnknownWhy, noIndex),
		}
		if t, ok := titles[r.SourceID]; ok {
			row.SourceTitle = new(t)
		}
		if key := versionKey(r.Version, r.Hash); key != nil {
			if f, ok := series[r.SourceID][*key]; ok {
				row.VersionFacts = &f
			}
		}
		if noIndex == nil {
			row.LiveChunks, row.DeletedIndexed = available(r.Chunks), available(r.DeletedIndexed)
		} else {
			row.LiveChunks, row.DeletedIndexed = na[int](*noIndex), na[bool](*noIndex)
		}
		items[i] = row
	}
	return items
}

// sourcesTotalsOf are the totals of the sources list: the index ones are n/a without index writes.
func sourcesTotalsOf(t sourcesTotals, noIndex *unavailability) SourcesTotals {
	out := SourcesTotals{Observed: available(t.Observed), ChangedInRange: available(t.Changed)}
	if noIndex != nil {
		out.DeletedIndexed, out.IndexBehind = na[int](*noIndex), na[int](*noIndex)
		return out
	}
	out.DeletedIndexed, out.IndexBehind = available(t.DeletedIndexed), available(t.Behind)
	return out
}

// isoOf formats an optional instant as ISO 8601 with milliseconds.
func isoOf(t *time.Time) *string {
	if t == nil {
		return nil
	}
	return new(wire.ISO(*t))
}

func recordVersionRowOf(r recordVersionRow) RecordVersionRow {
	source, id := "", r.SourceID
	if r.DataSource != nil {
		source = *r.DataSource
	}
	if r.RecordID != nil {
		id = *r.RecordID
	}
	return RecordVersionRow{
		SourceID: r.SourceID, Source: source, ID: id, LastReadAt: isoOf(r.LastReadAt), Reads: r.Reads,
		LastWrittenVersion: r.LastVersion, LastWrittenAt: isoOf(r.LastWrittenAt), Writer: r.Writer, Writes: r.Writes,
	}
}

// firstCounts are the totals and guard counts of the first row: they are the same on all.
func firstCounts[T any](rows []T, counts func(T) neverCounts) neverCounts {
	if len(rows) == 0 {
		return neverCounts{}
	}
	return counts(rows[0])
}

// titleOf is the title of a source in titles; nil when the source is unknown or has no id.
func titleOf(sourceID *string, titles map[string]string) *string {
	if sourceID == nil {
		return nil
	}
	if t, ok := titles[*sourceID]; ok {
		return new(t)
	}
	return nil
}

func neverDocumentRow(r neverDocument, titles map[string]string) NeverDocumentRow {
	row := NeverDocumentRow{
		SourceID: r.SourceID, IndexCount: r.IndexCount, LiveChunks: r.LiveChunks, NeverRetrievedChunks: r.Never,
		FullyNeverRetrieved: r.Never == r.LiveChunks, InIndexSince: wire.ISO(parseISO(r.Since)),
	}
	row.SourceTitle = titleOf(r.SourceID, titles)
	return row
}

func neverChunkRow(r neverChunk, titles map[string]string) NeverChunkRow {
	row := NeverChunkRow{
		ChunkID: r.ChunkID, IndexName: r.IndexName, SourceID: r.SourceID, Version: r.SourceVersion,
		InIndexSince: wire.ISO(parseISO(r.Since)),
	}
	row.SourceTitle = titleOf(r.SourceID, titles)
	return row
}

// firstSafeInt is the first part of a decoded cursor when it is a safe integer.
func firstSafeInt(parts []any) (int64, bool) {
	if len(parts) < 1 {
		return 0, false
	}
	return safeInt(parts[0])
}

// secondKey is the second part of a decoded cursor when it is a 32-character hex key.
func secondKey(parts []any) (string, bool) {
	if len(parts) < 2 {
		return "", false
	}
	return isKey(parts[1])
}

// firstCursorTime is the first part of a decoded cursor when it is a valid time in the form Postgres prints.
func firstCursorTime(parts []any) (string, bool) {
	if len(parts) < 1 {
		return "", false
	}
	s, ok := parts[0].(string)
	if !ok || !validCursorTime(s) {
		return "", false
	}
	return s, true
}
