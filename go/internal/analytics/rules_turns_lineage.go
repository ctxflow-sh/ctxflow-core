package analytics

import (
	"sort"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

// The lineage verdict of a retrieved item: the state of its chunk in the index and of its source when it was retrieved.
// This port decides the verdicts that need no observer event: an item that cannot be checked, a record, an item with no
// retrieval time or no source id, and an environment with no index or source signal. An item that needs the events of
// the index or of the source reads is reported as not observed; the full evaluation is `evaluateItems`.

// ItemLineage is the lineage of one item.
type ItemLineage struct {
	T                  *string
	TOrigin            *string
	Validity           string
	ValidityReasonCode string
	ValidityReason     string
	ValidityUnlockedBy *string
	SourceState        string
	SourceReasonCode   string
	SourceReason       string
	SourceUnlockedBy   *string
	Published          PublishedSource
	Latest             *LatestSource
	HashOrigin         *string
	VersionsLookedUp   bool
	Confidence         string
	IndexNames         []string
	IndexEventIDs      []int64
	SourceEventIDs     []int64
	EvidenceIDs        []int64
}

// PublishedSource is what the source that decides published at the time of the retrieval.
type PublishedSource struct {
	SourceName   *string
	Hash         *string
	Version      *string
	VersionFacts *VersionFacts
	Level        *string
}

// lineageReasonText is the sentence of each reason code of chunk validity and source state.
var lineageReasonText = map[string]string{
	"in_interval":                "The chunk was in the index when it was retrieved",
	"deleted_before_t":           "The chunk had been deleted from the index when it was retrieved",
	"not_indexed_yet":            "The chunk was not in the index yet when it was retrieved",
	"never_observed":             "No write of this chunk was seen before the retrieval",
	"no_index_signal":            "The environment has no index events",
	"not_a_chunk":                "The item is not a chunk, so it has no index entry",
	"no_retrieval_time":          "The retrieval has no start time",
	"within_poll_window":         "The retrieval happened inside the uncertainty window of the change: it may have come before or after",
	"resync_gap":                 "The retrieval falls in the gap that a resync baseline closes, and the baseline changes the state",
	"multiple_indexes":           "Two indexes disagree about the chunk, or about its source hash, at that time",
	"source_deleted":             "The source was deleted when the chunk was retrieved",
	"chunk_deleted":              "The chunk had been deleted from the index when it was retrieved",
	"hash_mismatch":              "The hash of the chunk differs from the source hash published at that time",
	"hash_match":                 "The hash of the chunk equals the source hash published at that time",
	"version_mismatch":           "The pipeline had already read another version of the source than the chunk's when it was retrieved",
	"version_match":              "The version of the chunk was the one the pipeline had read from the source when it was retrieved",
	"not_verifiable":             "The item cannot be checked against the index: it has neither an id nor a text. It counts as neither up to date nor stale",
	"hash_ambiguous":             "The item has no known id and its text hash matches two or more chunks written to the index: it cannot be tied to one",
	"content_mismatch":           "The text the store returned is not the text the pipeline wrote under that id: neither current nor stale",
	"multiple_sources":           "Two sources publish the same source id with different hashes at that time",
	"no_source_id":               "The item does not declare ctxflow.source_id",
	"no_item_hash":               "Neither the span nor the index interval gives ctxflow.source_hash for the item",
	"source_not_observed":        "No read of the source was seen before the retrieval",
	"source_level_versions_only": "The source read carries a version but no hash of the original",
	"no_published_hash":          "The source read carries no source hash to compare",
	"no_source_signal":           "The environment has no source reads",
}

var lineageUnlockedBy = map[string]string{
	"no_index_signal":   signalCatalog[SignalIndexWrites].name + ": " + signalCatalog[SignalIndexWrites].unlockedBy,
	"no_source_signal":  signalCatalog[SignalSourceReads].name + ": " + signalCatalog[SignalSourceReads].unlockedBy,
	"no_retrieval_time": "A start time on the tool call or turn span",
	"never_observed":    "Ingestion with ctxflow-otel (index writes) running when the chunk was written: only chunks written after it started can be judged",
	"no_source_id":      "ctxflow.source_id in document.metadata of the retriever spans",
	"no_item_hash": "ctxflow.source_hash and ctxflow.source_version in document.metadata of the retriever spans (the ingestion writes them " +
		"with ctxflow-otel)",
	"source_not_observed": "Ingestion with ctxflow-otel (source reads) that read the source before the retrieval: only retrievals after its first " +
		"read can be judged",
	"source_level_versions_only": "ctxflow.source_hash on the source reads of the ingestion (the ctxflow SDK sends it)",
	"no_published_hash":          "ctxflow.source_hash on the source reads of the ingestion, or an explicit source version (CTXFLOW_SOURCE_VERSION)",
}

func unlockedByOf(code string) *string {
	if u, ok := lineageUnlockedBy[code]; ok {
		return &u
	}
	return nil
}

// LatestSource is the newest read of the source of an item, at any time.
type LatestSource struct {
	Version      *string
	VersionFacts *VersionFacts
	Hash         *string
	ObservedAt   string
	Deleted      bool
	Level        string
}

func isoOfMicros(us int64) string { return wire.ISO(time.UnixMicro(us)) }

// publishedOfEvent is the version and hash that a source event publishes (none for a delete, no hash at the versions-only level).
func publishedOfEvent(e SourceEvent) (version, hash *string) {
	if e.Op == "delete" {
		return nil, nil
	}
	if e.Level == levelVersionsOnly {
		return e.Version, nil
	}
	return e.Version, e.SourceHash
}

func latestOfEvent(facts *VersionFacts, e *SourceEvent) *LatestSource {
	if e == nil {
		return nil
	}
	version, hash := publishedOfEvent(*e)
	return &LatestSource{Version: version, VersionFacts: facts, Hash: hash, ObservedAt: isoOfMicros(e.ObservedAt), Deleted: e.Op == "delete", Level: e.Level}
}

func uniqSortedSeqs(lists ...[]int64) []int64 {
	seen := map[int64]bool{}
	out := []int64{}
	for _, l := range lists {
		for _, n := range l {
			if !seen[n] {
				seen[n] = true
				out = append(out, n)
			}
		}
	}
	sort.Slice(out, func(a, b int) bool { return out[a] < out[b] })
	return out
}

func nonNilSeqs(l []int64) []int64 {
	if l == nil {
		return []int64{}
	}
	return l
}

func nonNilStrings(l []string) []string {
	if l == nil {
		return []string{}
	}
	return l
}

// itemLineageOf is the wire lineage of an evaluated item. versionFacts gives the facts of a version key in the series
// of the item's source.
func itemLineageOf(item LineageItem, ev EvaluatedItem, versionFacts func(key *string) *VersionFacts, looksUp bool) ItemLineage {
	v := ev.Verdict
	var t *string
	if item.T != nil {
		t = strp(isoOfMicros(*item.T))
	}
	var latest *LatestSource
	if ev.Latest != nil {
		version, hash := publishedOfEvent(*ev.Latest)
		latest = latestOfEvent(versionFacts(versionKey(version, hash)), ev.Latest)
	}
	validityUnlock, sourceUnlock := (*string)(nil), (*string)(nil)
	if v.Validity == "unknown" {
		validityUnlock = unlockedByOf(v.ValidityReasonCode)
	}
	if v.SourceState == "unknown" {
		sourceUnlock = unlockedByOf(v.SourceReasonCode)
	}
	return ItemLineage{
		T: t, TOrigin: item.TOrigin,
		Validity: v.Validity, ValidityReasonCode: v.ValidityReasonCode, ValidityReason: lineageReasonText[v.ValidityReasonCode], ValidityUnlockedBy: validityUnlock,
		SourceState: v.SourceState, SourceReasonCode: v.SourceReasonCode, SourceReason: lineageReasonText[v.SourceReasonCode], SourceUnlockedBy: sourceUnlock,
		Published: PublishedSource{
			SourceName: v.SourceName, Hash: v.PublishedHash, Version: v.PublishedVersion,
			VersionFacts: versionFacts(versionKey(v.PublishedVersion, v.PublishedHash)), Level: v.PublishedLevel,
		},
		HashOrigin: v.HashOrigin, VersionsLookedUp: looksUp, Latest: latest, Confidence: v.Confidence,
		IndexNames: nonNilStrings(v.IndexNames), IndexEventIDs: nonNilSeqs(v.IndexEventSeqs), SourceEventIDs: nonNilSeqs(v.SourceEventSeqs),
		EvidenceIDs: uniqSortedSeqs(v.IndexEvidenceSeqs, v.SourceEvidenceSeqs),
	}
}
