package analytics

// The lineage verdict of a retrieved item: the state of its chunk in the index and of its source when it was retrieved.
// This port decides the verdicts that need no observer event: an item that cannot be checked, a record, an item with no
// retrieval time or no source id, and an environment with no index or source signal. An item that needs the events of
// the index or of the source reads is reported as not observed; the full evaluation is not ported yet.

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

// lineageReasonText is the sentence of each reason code the gated verdicts use.
var lineageReasonText = map[string]string{
	"never_observed":      "No write of this chunk was seen before the retrieval",
	"no_index_signal":     "The environment has no index events",
	"not_a_chunk":         "The item is not a chunk, so it has no index entry",
	"no_retrieval_time":   "The retrieval has no start time",
	"not_verifiable":      "The item cannot be checked against the index: it has neither an id nor a text. It counts as neither up to date nor stale",
	"no_source_id":        "The item does not declare ctxflow.source_id",
	"source_not_observed": "No read of the source was seen before the retrieval",
	"no_source_signal":    "The environment has no source reads",
}

var lineageUnlockedBy = map[string]string{
	"no_index_signal":   signalCatalog[S9].name + ": " + signalCatalog[S9].unlockedBy,
	"no_source_signal":  signalCatalog[S10].name + ": " + signalCatalog[S10].unlockedBy,
	"no_retrieval_time": "A start time on the tool call or turn span",
	"never_observed":    "Ingestion with ctxflow-otel (index writes) running when the chunk was written: only chunks written after it started can be judged",
	"no_source_id":      "ctxflow.source_id in document.metadata of the retriever spans",
	"source_not_observed": "Ingestion with ctxflow-otel (source reads) that read the source before the retrieval: only retrievals after its first " +
		"read can be judged",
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
