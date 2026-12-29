package analytics

// IndexCoverage is the declared-source coverage of one index: live chunks with a source id and version, over live chunks.
type IndexCoverage struct {
	IndexName  string        `json:"indexName"`
	Level      string        `json:"level" enum:"versions-only,content-hashes"`
	LiveChunks int           `json:"liveChunks"`
	Coverage   Figure[Ratio] `json:"coverage"`
}

// CoverageSection is the coverage of the live chunks per index and in total.
type CoverageSection struct {
	Indexes []IndexCoverage `json:"indexes"`
	Total   Figure[Ratio]   `json:"total"`
}

// IDStabilityRow is the ID stability of one id mode.
type IDStabilityRow struct {
	IDMode    string        `json:"idMode" enum:"default,deterministic,unknown"`
	Stability Figure[Ratio] `json:"stability"`
}

// DailyChange is the changes of one UTC day.
type DailyChange struct {
	Day       string `json:"day"`
	Inserts   int    `json:"inserts"`
	Updates   int    `json:"updates"`
	Deletes   int    `json:"deletes"`
	Total     int    `json:"total"`
	Baselines int    `json:"baselines"`
}

// DailyChanges is the series of changes per day.
type DailyChanges struct {
	Range AppliedRange  `json:"range"`
	Total int           `json:"total"`
	Peak  int           `json:"peak"`
	Days  []DailyChange `json:"days"`
}

// LagPending is the source versions read and not written to any index.
type LagPending struct {
	Count      int      `json:"count"`
	OldestAgeS *float64 `json:"oldestAgeS" nullable:"true"`
}

// LagStats is one lag measure over the changes it could be measured on.
type LagStats struct {
	MedianSeconds *float64 `json:"medianSeconds" nullable:"true" doc:"Interpolated linearly between the two nearest changes."`
	P95Seconds    *float64 `json:"p95Seconds" nullable:"true" doc:"Interpolated linearly between the two nearest changes."`
	MaxS          *float64 `json:"maxS" nullable:"true"`
	Measured      int      `json:"measured"`
}

// IndexLag is the time until a new source version is first written to the index. The two measures are never mixed.
type IndexLag struct {
	// FromChange runs from when the source changed, as its parse declares it.
	FromChange Figure[LagStats]
	// FromRead is pipeline time, from the first parse, for the changes that do not say when the source changed.
	FromRead Figure[LagStats]
	// InitialLoad counts the changes made before the first write of their index; they are not in FromChange.
	InitialLoad int
	Pending     LagPending
}

// IndexHealth is the response of the index health view.
type IndexHealth struct {
	EnvironmentID string                   `json:"environmentId"`
	AsOf          string                   `json:"asOf"`
	Range         AppliedRange             `json:"range"`
	Coverage      CoverageSection          `json:"coverage"`
	IDStability   Figure[[]IDStabilityRow] `json:"idStability"`
	Daily         Figure[DailyChanges]     `json:"daily"`
	Lag           Figure[IndexLag]         `json:"lag"`
}

// SourceRow is one source with its last version and whether the index has it.
type SourceRow struct {
	SourceName     string        `json:"sourceName"`
	SourceID       string        `json:"sourceId"`
	SourceTitle    *string       `json:"sourceTitle" nullable:"true"`
	Version        *string       `json:"version" nullable:"true"`
	VersionFacts   *VersionFacts `json:"versionFacts"`
	Hash           *string       `json:"hash" nullable:"true"`
	Level          string        `json:"level" enum:"versions-only,content-hashes"`
	Op             string        `json:"op" enum:"insert,update,delete"`
	LastChangedAt  *string       `json:"lastChangedAt" nullable:"true"`
	FirstObserved  string        `json:"firstObservedAt"`
	LiveChunks     Figure[int]   `json:"liveChunks"`
	IndexUpToDate  Figure[bool]  `json:"indexUpToDate"`
	DeletedIndexed Figure[bool]  `json:"deletedStillIndexed"`
}

// SourcesTotals are the totals over every source.
type SourcesTotals struct {
	Observed       Figure[int] `json:"observed"`
	ChangedInRange Figure[int] `json:"changedInRange"`
	DeletedIndexed Figure[int] `json:"deletedStillIndexed"`
	IndexBehind    Figure[int] `json:"indexBehind"`
}

// SourceFreshness is the response of the source freshness view.
type SourceFreshness struct {
	EnvironmentID string        `json:"environmentId"`
	Range         AppliedRange  `json:"range"`
	Sort          string        `json:"sort" enum:"deleted_indexed_first"`
	Totals        SourcesTotals `json:"totals"`
	Items         []SourceRow   `json:"items"`
	NextCursor    *string       `json:"nextCursor" nullable:"true" minLength:"1"`
}

// RecordSourceRow is a data source with the distinct records read from it and written to it.
type RecordSourceRow struct {
	DataSource string `json:"dataSource"`
	Records    int    `json:"records"`
	Written    int    `json:"written"`
}

// RecordsRead is the response of the records view.
type RecordsRead struct {
	EnvironmentID string            `json:"environmentId"`
	Range         AppliedRange      `json:"range"`
	Items         []RecordSourceRow `json:"items"`
	NextCursor    *string           `json:"nextCursor" nullable:"true" minLength:"1"`
}

// RecordVersionRow is one record: when it was last read and its last written version.
type RecordVersionRow struct {
	SourceID           string  `json:"sourceId"`
	Source             string  `json:"source"`
	ID                 string  `json:"id"`
	LastReadAt         *string `json:"lastReadAt" nullable:"true"`
	Reads              int     `json:"reads"`
	LastWrittenVersion *string `json:"lastWrittenVersion" nullable:"true"`
	LastWrittenAt      *string `json:"lastWrittenAt" nullable:"true"`
	Writer             *string `json:"writer" nullable:"true"`
	Writes             int     `json:"writes"`
}

// RecordVersionsPage is the response of the record versions view.
type RecordVersionsPage struct {
	Window     AppliedWindow      `json:"window"`
	Items      []RecordVersionRow `json:"items"`
	NextCursor *string            `json:"nextCursor" nullable:"true" minLength:"1"`
}

// DeliveredBucket is the turns that were delivered a number of chunks in a range.
type DeliveredBucket struct {
	Label string `json:"label"`
	Turns int    `json:"turns"`
}

// DeliveredDocument is a document and how many times its chunks were delivered.
type DeliveredDocument struct {
	SourceID    string  `json:"sourceId"`
	SourceTitle *string `json:"sourceTitle" nullable:"true"`
	Delivered   int     `json:"delivered"`
	Turns       int     `json:"turns"`
}

// DeliveredContent is what the model was handed in a range.
type DeliveredContent struct {
	Chunks       int                 `json:"chunks"`
	Turns        int                 `json:"turns"`
	PerTurn      *float64            `json:"perTurn" nullable:"true"`
	Distribution []DeliveredBucket   `json:"distribution"`
	TopDocuments []DeliveredDocument `json:"topDocuments"`
}

// Delivered is the response of the context delivered view.
type Delivered struct {
	EnvironmentID string                   `json:"environmentId"`
	Range         AppliedRange             `json:"range"`
	Result        Figure[DeliveredContent] `json:"result"`
}

// MatchGuard is the guard against a false 0: do the retrieved ids exist in the index?
type MatchGuard struct {
	MatchRate           *Ratio `json:"matchRate"`
	RetrievalIDCoverage *Ratio `json:"retrievalIdCoverage"`
	Complete            bool   `json:"complete"`
}

// NeverDocumentRow is a document with live chunks nobody retrieved.
type NeverDocumentRow struct {
	SourceID             *string `json:"sourceId" nullable:"true"`
	SourceTitle          *string `json:"sourceTitle" nullable:"true"`
	IndexCount           int     `json:"indexCount"`
	LiveChunks           int     `json:"liveChunks"`
	NeverRetrievedChunks int     `json:"neverRetrievedChunks"`
	FullyNeverRetrieved  bool    `json:"fullyNeverRetrieved"`
	InIndexSince         string  `json:"inIndexSince"`
}

// NeverChunkRow is a live chunk nobody retrieved.
type NeverChunkRow struct {
	ChunkID      string  `json:"chunkId"`
	IndexName    string  `json:"indexName"`
	SourceID     *string `json:"sourceId" nullable:"true"`
	SourceTitle  *string `json:"sourceTitle" nullable:"true"`
	Version      *string `json:"version" nullable:"true"`
	InIndexSince string  `json:"inIndexSince"`
}

// NeverRetrievedPage is a page of documents or of chunks; Level tells which list holds the rows.
type NeverRetrievedPage struct {
	Level      string             `json:"level" enum:"documents,chunks"`
	Documents  []NeverDocumentRow `json:"-"`
	Chunks     []NeverChunkRow    `json:"-"`
	NextCursor *string            `json:"nextCursor" nullable:"true" minLength:"1"`
}

// NeverRetrievedContent is the figure of the never retrieved view.
type NeverRetrievedContent struct {
	Guard MatchGuard         `json:"guard"`
	Total Ratio              `json:"total"`
	Page  NeverRetrievedPage `json:"page"`
}

// NeverRetrieved is the response of the never retrieved view.
type NeverRetrieved struct {
	EnvironmentID string                        `json:"environmentId"`
	Range         AppliedRange                  `json:"range"`
	Result        Figure[NeverRetrievedContent] `json:"result"`
}

// VersionFacts are the facts of one version of a source: the declared value (nil when told apart by hash only), its
// position in the series and when it was first seen.
type VersionFacts struct {
	Value          *string `json:"value" nullable:"true"`
	VersionOrdinal int     `json:"versionOrdinal"`
	FirstSeenAt    *string `json:"firstSeenAt" nullable:"true" format:"date-time"`
}

// hashAlias is a content hash that a version of a source was seen with.
type hashAlias struct {
	hash string
	fact VersionFacts
}

// addHashAliases makes each hash of a version point at that version (the earliest one when it is under two), unless the
// hash is itself the key of another one. Both maps are by source id.
func addHashAliases(versions map[string]map[string]VersionFacts, aliases map[string][]hashAlias) {
	for id, forSource := range versions {
		for _, a := range aliases[id] {
			if _, ok := forSource[a.hash]; !ok {
				forSource[a.hash] = a.fact
			}
		}
	}
}

// SignalCoverage is the units that carry a signal over the units that could.
type SignalCoverage struct {
	Numerator   int `json:"numerator"`
	Denominator int `json:"denominator"`
}

// SignalUnlock is a metric, an omission kind or a view that needs a signal.
type SignalUnlock struct {
	Kind  string `json:"kind" enum:"metric,omission,view"`
	ID    string `json:"id"`
	Label string `json:"label"`
}

// SignalCapability is one signal of an environment.
type SignalCapability struct {
	Signal         string          `json:"signal"`
	Name           string          `json:"name"`
	Present        bool            `json:"present"`
	FirstSeen      *string         `json:"firstSeen" nullable:"true"`
	LastSeen       *string         `json:"lastSeen" nullable:"true"`
	Coverage       *SignalCoverage `json:"coverage"`
	UnlockedBy     *string         `json:"unlockedBy" nullable:"true"`
	Collected      bool            `json:"collected"`
	State          string          `json:"state" enum:"active,stopped,never_seen,not_collected"`
	StoppedDaysAgo *int            `json:"stoppedDaysAgo" nullable:"true"`
	EmitsOnChange  bool            `json:"emitsOnChange"`
	DocsPath       *string         `json:"docsPath" nullable:"true"`
	Unlocks        []SignalUnlock  `json:"unlocks"`
}

// DerivedCapability is a capability derived from rows the core keeps: calls, record reads or record writes.
type DerivedCapability struct {
	ID         string  `json:"id" enum:"calls,record_reads,record_writes"`
	Name       string  `json:"name"`
	Side       string  `json:"side" enum:"agent,ingestion"`
	Present    bool    `json:"present"`
	LastSeen   *string `json:"lastSeen" nullable:"true"`
	UnlockedBy *string `json:"unlockedBy" nullable:"true"`
}

// IgnoredAttributeKey is one of the most frequent ignored keys.
type IgnoredAttributeKey struct {
	Key    string `json:"key"`
	Reason string `json:"reason" enum:"unknown_key,over_limit,unusable_evaluation"`
	Count  int    `json:"count"`
}

// IgnoredByReason is the ignored attributes per reason.
type IgnoredByReason struct {
	UnknownKey int `json:"unknown_key"`
	OverLimit  int `json:"over_limit"`
	// UnusableEvaluation counts the evaluation results that gave no score.
	UnusableEvaluation int `json:"unusable_evaluation"`
}

// IgnoredAttributesSummary is what the ingest left out in the last 7 days.
type IgnoredAttributesSummary struct {
	Total    int                   `json:"total"`
	ByReason IgnoredByReason       `json:"byReason"`
	TopKeys  []IgnoredAttributeKey `json:"topKeys"`
	LastSeen *string               `json:"lastSeen" nullable:"true"`
}

// EnvironmentCapabilities is the response of the capabilities read: always every signal of the catalog and the three derived rows.
type EnvironmentCapabilities struct {
	EnvironmentID     string                   `json:"environmentId"`
	Signals           []SignalCapability       `json:"signals"`
	Derived           []DerivedCapability      `json:"derived"`
	IgnoredAttributes IgnoredAttributesSummary `json:"ignoredAttributes"`
}

// Tag is the level of a page of documents.
func (NeverDocumentRow) Tag() string { return "documents" }

// Tag is the level of a page of chunks.
func (NeverChunkRow) Tag() string { return "chunks" }
