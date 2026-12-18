package analytics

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

// lineageSubject is what the verdict reads of an item.
type lineageSubject struct {
	verifiable bool
	kind       string
	sourceID   *string
	hasTime    bool
}

// lineageReasonText is the sentence of each reason code of C4 and C6.
var lineageReasonText = map[string]string{
	"in_interval":         "The chunk was in the index when it was retrieved",
	"deleted_before_t":    "The chunk had been deleted from the index when it was retrieved",
	"not_indexed_yet":     "The chunk was not in the index yet when it was retrieved",
	"never_observed":      "No write of this chunk was seen before the retrieval",
	"no_index_signal":     "The environment has no index events",
	"not_a_chunk":         "The item is not a chunk, so it has no index entry",
	"no_retrieval_time":   "The retrieval has no start time",
	"within_poll_window":  "The retrieval happened inside the uncertainty window of the change: it may have come before or after",
	"resync_gap":          "The retrieval falls in the gap that a resync baseline closes, and the baseline changes the state",
	"multiple_indexes":    "Two indexes disagree about the chunk, or about its source hash, at that time",
	"source_deleted":      "The source was deleted when the chunk was retrieved",
	"chunk_deleted":       "The chunk had been deleted from the index when it was retrieved",
	"hash_mismatch":       "The hash of the chunk differs from the source hash published at that time",
	"hash_match":          "The hash of the chunk equals the source hash published at that time",
	"version_mismatch":    "The pipeline had already read another version of the source than the chunk's when it was retrieved",
	"version_match":       "The version of the chunk was the one the pipeline had read from the source when it was retrieved",
	"not_verifiable":      "The item cannot be checked against the index: it has neither an id nor a text. It counts as neither up to date nor stale",
	"hash_ambiguous":      "The item has no known id and its text hash matches two or more chunks written to the index: it cannot be tied to one",
	"content_mismatch":    "The text the store returned is not the text the pipeline wrote under that id: neither current nor stale",
	"multiple_sources":    "Two sources publish the same source id with different hashes at that time",
	"no_source_id":        "The item does not declare ctxflow.source_id",
	"no_item_hash":        "Neither the span nor the index interval gives ctxflow.source_hash for the item",
	"source_not_observed": "No read of the source was seen before the retrieval",
	"source_level_n1":     "The source read carries a version but no hash of the original",
	"no_published_hash":   "The source read carries no source hash to compare",
	"no_source_signal":    "The environment has no source reads",
}

var lineageUnlockedBy = map[string]string{
	"no_index_signal":   signalCatalog[S9].name + ": " + signalCatalog[S9].unlockedBy,
	"no_source_signal":  signalCatalog[S10].name + ": " + signalCatalog[S10].unlockedBy,
	"no_retrieval_time": "A start time on the tool call or turn span",
	"never_observed":    "Ingestion with ctxflow-otel (index writes) running when the chunk was written: only chunks written after it started can be judged",
	"no_source_id":      "ctxflow.source_id in document.metadata of the retriever spans",
	"no_item_hash": "ctxflow.source_hash and ctxflow.source_version in document.metadata of the retriever spans (the ingestion writes them " +
		"with ctxflow-otel)",
	"source_not_observed": "Ingestion with ctxflow-otel (source reads) that read the source before the retrieval: only retrievals after its first " +
		"read can be judged",
	"source_level_n1":   "ctxflow.source_hash on the source reads of the ingestion (the ctxflow SDK sends it)",
	"no_published_hash": "ctxflow.source_hash on the source reads of the ingestion, or an explicit source version (CTXFLOW_SOURCE_VERSION)",
}

func unlockedByOf(code string) *string {
	if u, ok := lineageUnlockedBy[code]; ok {
		return &u
	}
	return nil
}

// c4Gate is the validity of a chunk before any index event is read.
func c4Gate(s lineageSubject, present map[Signal]bool) string {
	switch {
	case !s.verifiable:
		return "not_verifiable"
	case s.kind != "chunk":
		return "not_a_chunk"
	case !s.hasTime:
		return "no_retrieval_time"
	case !present[S9]:
		return "no_index_signal"
	}
	return "never_observed"
}

// c6Gate is the state of the source before any source read is read.
func c6Gate(s lineageSubject, present map[Signal]bool) string {
	switch {
	case !s.verifiable:
		return "not_verifiable"
	case s.sourceID == nil:
		return "no_source_id"
	case !s.hasTime:
		return "no_retrieval_time"
	case !present[S10]:
		return "no_source_signal"
	}
	return "source_not_observed"
}

func lineageOf(s lineageSubject, present map[Signal]bool) ItemLineage {
	c4, c6 := c4Gate(s, present), c6Gate(s, present)
	return ItemLineage{
		Validity: "unknown", ValidityReasonCode: c4, ValidityReason: lineageReasonText[c4], ValidityUnlockedBy: unlockedByOf(c4),
		SourceState: "unknown", SourceReasonCode: c6, SourceReason: lineageReasonText[c6], SourceUnlockedBy: unlockedByOf(c6),
		Confidence: "unresolved", IndexNames: []string{}, IndexEventIDs: []int64{}, SourceEventIDs: []int64{}, EvidenceIDs: []int64{},
	}
}
