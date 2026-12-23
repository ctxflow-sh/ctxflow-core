package analytics

import "github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"

// The bodies of the responses: the wire shape of the figures and of the objects that may be null. The domain types
// hold plain pointers; the contract needs api.Nullable for an object, so a body copies a domain value into it.

// FigureBody is a Figure on the wire: the value is T or null. The document describes it as one of three shapes by
// status, so a client can tell whether `value` is set.
type FigureBody[T any] struct {
	Status     string          `json:"status" enum:"available,partial,unavailable"`
	Value      api.Nullable[T] `json:"value"`
	Reason     *string         `json:"reason" nullable:"true"`
	UnlockedBy *string         `json:"unlockedBy" nullable:"true"`
	DocsPath   *string         `json:"docsPath" nullable:"true"`
}

// Schema is the figure as the union of its shapes.
func (FigureBody[T]) Schema(r api.Registry) *api.Schema {
	return api.FigureSchema[T](r, "AnalyticsFigureBody")
}

func nullableOf[T any](v *T) api.Nullable[T] { return api.Nullable[T]{Value: v} }

func figureBody[T any](f Figure[T]) FigureBody[T] {
	return FigureBody[T]{Status: f.Status, Value: nullableOf(f.Value), Reason: f.Reason, UnlockedBy: f.UnlockedBy, DocsPath: f.DocsPath}
}

// IndexCoverageBody is the declared-source coverage of one index.
type IndexCoverageBody struct {
	IndexName  string            `json:"indexName"`
	Level      string            `json:"level" enum:"versions-only,content-hashes"`
	LiveChunks int               `json:"liveChunks"`
	Coverage   FigureBody[Ratio] `json:"coverage"`
}

// CoverageSectionBody is the coverage per index and in total.
type CoverageSectionBody struct {
	Indexes []IndexCoverageBody `json:"indexes"`
	Total   FigureBody[Ratio]   `json:"total"`
}

// IDStabilityRowBody is the ID stability of one id mode.
type IDStabilityRowBody struct {
	IDMode    string            `json:"idMode" enum:"default,deterministic,unknown"`
	Stability FigureBody[Ratio] `json:"stability"`
}

// IndexLagBody is the index lag: the two measures, never mixed.
type IndexLagBody struct {
	FromChange  FigureBody[LagStats] `json:"fromChange" doc:"From when the source changed (ctxflow.source_modified_at on its parse) to the first index write of the version. A change belongs to the range by the end of the span of its first write."`
	FromRead    FigureBody[LagStats] `json:"fromRead" doc:"Pipeline time, from the first parse of the version to its first index write, for changes without a source change time. The parse is one of the pipeline that wrote (the same service.name) when it reported one, else of any pipeline. It does not say how long the source was out of date. A change belongs to the range by the end of the span of its first write."`
	InitialLoad int                  `json:"initialLoad" doc:"Changes made before the first write of their index; not in fromChange."`
	Pending     LagPending           `json:"pending" doc:"Versions read in the range (a parse belongs to it by its start) and not written."`
}

func indexLagBody(f Figure[IndexLag]) FigureBody[IndexLagBody] {
	out := FigureBody[IndexLagBody]{Status: f.Status, Reason: f.Reason, UnlockedBy: f.UnlockedBy, DocsPath: f.DocsPath}
	if f.Value != nil {
		v := *f.Value
		out.Value = nullableOf(&IndexLagBody{
			FromChange: figureBody(v.FromChange), FromRead: figureBody(v.FromRead), InitialLoad: v.InitialLoad, Pending: v.Pending,
		})
	}
	return out
}

// IndexHealthBody is the response of the index health view.
type IndexHealthBody struct {
	EnvironmentID string                           `json:"environmentId"`
	AsOf          string                           `json:"asOf"`
	Range         AppliedRange                     `json:"range"`
	Coverage      CoverageSectionBody              `json:"coverage"`
	IDStability   FigureBody[[]IDStabilityRowBody] `json:"idStability" doc:"Chunks that kept their id when a source version was re-ingested unchanged. A comparison needs the text hash of every chunk in both writes."`
	Daily         FigureBody[DailyChanges]         `json:"daily"`
	Lag           FigureBody[IndexLagBody]         `json:"lag"`
}

func indexHealthBody(h IndexHealth) IndexHealthBody {
	idx := make([]IndexCoverageBody, len(h.Coverage.Indexes))
	for i, c := range h.Coverage.Indexes {
		idx[i] = IndexCoverageBody{IndexName: c.IndexName, Level: c.Level, LiveChunks: c.LiveChunks, Coverage: figureBody(c.Coverage)}
	}
	return IndexHealthBody{
		EnvironmentID: h.EnvironmentID, AsOf: h.AsOf, Range: h.Range,
		Coverage:    CoverageSectionBody{Indexes: idx, Total: figureBody(h.Coverage.Total)},
		IDStability: idStabilityBody(h.IDStability), Daily: figureBody(h.Daily), Lag: indexLagBody(h.Lag),
	}
}

func idStabilityBody(f Figure[[]IDStabilityRow]) FigureBody[[]IDStabilityRowBody] {
	out := FigureBody[[]IDStabilityRowBody]{Status: f.Status, Reason: f.Reason, UnlockedBy: f.UnlockedBy, DocsPath: f.DocsPath}
	if f.Value != nil {
		rows := make([]IDStabilityRowBody, len(*f.Value))
		for i, r := range *f.Value {
			rows[i] = IDStabilityRowBody{IDMode: r.IDMode, Stability: figureBody(r.Stability)}
		}
		out.Value = nullableOf(&rows)
	}
	return out
}

// SourceRowBody is one source with its last version.
type SourceRowBody struct {
	SourceName     string                     `json:"sourceName"`
	SourceID       string                     `json:"sourceId"`
	SourceTitle    *string                    `json:"sourceTitle" nullable:"true"`
	Version        *string                    `json:"version" nullable:"true"`
	VersionFacts   api.Nullable[VersionFacts] `json:"versionFacts"`
	Hash           *string                    `json:"hash" nullable:"true"`
	Level          string                     `json:"level" enum:"versions-only,content-hashes"`
	Op             string                     `json:"op" enum:"insert,update,delete"`
	LastChangedAt  *string                    `json:"lastChangedAt" nullable:"true"`
	FirstObserved  string                     `json:"firstObservedAt"`
	LiveChunks     FigureBody[int]            `json:"liveChunks"`
	IndexUpToDate  FigureBody[bool]           `json:"indexUpToDate"`
	DeletedIndexed FigureBody[bool]           `json:"deletedStillIndexed"`
}

// SourcesTotalsBody are the totals over every source.
type SourcesTotalsBody struct {
	Observed       FigureBody[int] `json:"observed"`
	ChangedInRange FigureBody[int] `json:"changedInRange"`
	DeletedIndexed FigureBody[int] `json:"deletedStillIndexed"`
	IndexBehind    FigureBody[int] `json:"indexBehind"`
}

// SourceFreshnessBody is the response of the source freshness view.
type SourceFreshnessBody struct {
	EnvironmentID string            `json:"environmentId"`
	Range         AppliedRange      `json:"range"`
	Sort          string            `json:"sort" enum:"deleted_indexed_first"`
	Totals        SourcesTotalsBody `json:"totals"`
	Items         []SourceRowBody   `json:"items"`
	NextCursor    *string           `json:"nextCursor" nullable:"true" minLength:"1"`
}

func sourceFreshnessBody(s SourceFreshness) SourceFreshnessBody {
	items := make([]SourceRowBody, len(s.Items))
	for i, r := range s.Items {
		items[i] = SourceRowBody{
			SourceName: r.SourceName, SourceID: r.SourceID, SourceTitle: r.SourceTitle, Version: r.Version,
			VersionFacts: nullableOf(r.VersionFacts), Hash: r.Hash, Level: r.Level, Op: r.Op, LastChangedAt: r.LastChangedAt,
			FirstObserved: r.FirstObserved, LiveChunks: figureBody(r.LiveChunks), IndexUpToDate: figureBody(r.IndexUpToDate),
			DeletedIndexed: figureBody(r.DeletedIndexed),
		}
	}
	t := s.Totals
	return SourceFreshnessBody{
		EnvironmentID: s.EnvironmentID, Range: s.Range, Sort: s.Sort, Items: items, NextCursor: s.NextCursor,
		Totals: SourcesTotalsBody{
			Observed: figureBody(t.Observed), ChangedInRange: figureBody(t.ChangedInRange),
			DeletedIndexed: figureBody(t.DeletedIndexed), IndexBehind: figureBody(t.IndexBehind),
		},
	}
}

// DeliveredBody is the response of the context delivered view.
type DeliveredBody struct {
	EnvironmentID string                       `json:"environmentId"`
	Range         AppliedRange                 `json:"range"`
	Result        FigureBody[DeliveredContent] `json:"result"`
}

// MatchGuardBody is the guard against a false 0.
type MatchGuardBody struct {
	MatchRate           api.Nullable[Ratio] `json:"matchRate"`
	RetrievalIDCoverage api.Nullable[Ratio] `json:"retrievalIdCoverage"`
	Complete            bool                `json:"complete"`
}

// NeverItemsBody is the rows of a never retrieved page: a list of documents or a list of chunks.
type NeverItemsBody = api.Either[[]NeverDocumentRow, []NeverChunkRow]

// NeverRetrievedPageBody is a page of documents or of chunks; Level tells which list holds the rows.
type NeverRetrievedPageBody struct {
	Level      string         `json:"level" enum:"documents,chunks"`
	Items      NeverItemsBody `json:"items"`
	NextCursor *string        `json:"nextCursor" nullable:"true" minLength:"1"`
}

// Schema is the page of documents or the page of chunks, by level.
func (NeverRetrievedPageBody) Schema(r api.Registry) *api.Schema {
	return api.TaggedPageSchema[NeverDocumentRow, NeverChunkRow](r, "AnalyticsNeverRetrievedPageBody")
}

// NeverRetrievedContentBody is the figure of the never retrieved view.
type NeverRetrievedContentBody struct {
	Guard MatchGuardBody         `json:"guard"`
	Total Ratio                  `json:"total"`
	Page  NeverRetrievedPageBody `json:"page"`
}

// NeverRetrievedBody is the response of the never retrieved view.
type NeverRetrievedBody struct {
	EnvironmentID string                                `json:"environmentId"`
	Range         AppliedRange                          `json:"range"`
	Result        FigureBody[NeverRetrievedContentBody] `json:"result"`
}

func neverRetrievedBody(n NeverRetrieved) NeverRetrievedBody {
	out := NeverRetrievedBody{EnvironmentID: n.EnvironmentID, Range: n.Range}
	f := n.Result
	out.Result = FigureBody[NeverRetrievedContentBody]{Status: f.Status, Reason: f.Reason, UnlockedBy: f.UnlockedBy, DocsPath: f.DocsPath}
	if f.Value != nil {
		c, p := f.Value, f.Value.Page
		items := NeverItemsBody{A: &p.Documents}
		if p.Level == "chunks" {
			items = NeverItemsBody{B: &p.Chunks}
		}
		body := NeverRetrievedContentBody{
			Guard: MatchGuardBody{MatchRate: nullableOf(c.Guard.MatchRate), RetrievalIDCoverage: nullableOf(c.Guard.RetrievalIDCoverage), Complete: c.Guard.Complete},
			Total: c.Total, Page: NeverRetrievedPageBody{Level: p.Level, Items: items, NextCursor: p.NextCursor},
		}
		out.Result.Value = nullableOf(&body)
	}
	return out
}

// SignalCapabilityBody is one signal of an environment.
type SignalCapabilityBody struct {
	Signal         string                       `json:"signal" enum:"agent-turns,identity,tools,retrieval-ids,item-metadata,item-hash,usage,ingestion,index-writes,source-reads,target-system"`
	Name           string                       `json:"name"`
	Present        bool                         `json:"present"`
	FirstSeen      *string                      `json:"firstSeen" nullable:"true"`
	LastSeen       *string                      `json:"lastSeen" nullable:"true"`
	Coverage       api.Nullable[SignalCoverage] `json:"coverage"`
	UnlockedBy     *string                      `json:"unlockedBy" nullable:"true"`
	Collected      bool                         `json:"collected"`
	State          string                       `json:"state" enum:"active,stopped,never_seen,not_collected"`
	StoppedDaysAgo *int                         `json:"stoppedDaysAgo" nullable:"true"`
	EmitsOnChange  bool                         `json:"emitsOnChange"`
	DocsPath       *string                      `json:"docsPath" nullable:"true"`
	Unlocks        []SignalUnlock               `json:"unlocks"`
}

// EnvironmentCapabilitiesBody is the response of the capabilities read.
type EnvironmentCapabilitiesBody struct {
	EnvironmentID     string                   `json:"environmentId"`
	Signals           []SignalCapabilityBody   `json:"signals"`
	Derived           []DerivedCapability      `json:"derived"`
	IgnoredAttributes IgnoredAttributesSummary `json:"ignoredAttributes"`
}

func capabilitiesBody(c EnvironmentCapabilities) EnvironmentCapabilitiesBody {
	sigs := make([]SignalCapabilityBody, len(c.Signals))
	for i, s := range c.Signals {
		sigs[i] = SignalCapabilityBody{
			Signal: s.Signal, Name: s.Name, Present: s.Present, FirstSeen: s.FirstSeen, LastSeen: s.LastSeen,
			Coverage: nullableOf(s.Coverage), UnlockedBy: s.UnlockedBy, Collected: s.Collected, State: s.State,
			StoppedDaysAgo: s.StoppedDaysAgo, EmitsOnChange: s.EmitsOnChange, DocsPath: s.DocsPath, Unlocks: s.Unlocks,
		}
	}
	return EnvironmentCapabilitiesBody{EnvironmentID: c.EnvironmentID, Signals: sigs, Derived: c.Derived, IgnoredAttributes: c.IgnoredAttributes}
}
