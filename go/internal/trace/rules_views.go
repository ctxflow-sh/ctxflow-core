package trace

import (
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/scoring"
)

// Refs ----------------------------------------------------------------------------------------------------------

// SpanLink is the pair of hashed refs that opens one received span in the trace explorer.
type SpanLink struct {
	TraceRef  string `json:"traceRef"`
	SpanRef   string `json:"spanRef"`
	LedgerSeq *int64 `json:"ledgerSeq" nullable:"true" minimum:"1" doc:"Ledger sequence number of the current version of the span: opens its event with getLedgerEvent. Null when the read does not know it."`
}

// SpanLinkOf is the link of a span; ledgerSeq is the seq of its current version.
func SpanLinkOf(environmentID, traceID, spanID string, ledgerSeq int64) SpanLink {
	return SpanLink{TraceRef: wire.StableRef(environmentID, traceID), SpanRef: wire.StableRef(environmentID, traceID, spanID), LedgerSeq: &ledgerSeq}
}

// TurnRefOf is the ref of a turn: the natural key of its trace and root span.
func TurnRefOf(traceID, rootSpanID string) string { return traceID + "-" + rootSpanID }

// ConversationRefOf is the hashed ref of a conversation key.
func ConversationRefOf(environmentID, key string) string { return wire.StableRef(environmentID, key) }

// Read models (the wire shapes of the contract) --------------------------------------------------------------------

// SpanSummary is a received span as the lists show it.
type SpanSummary struct {
	TraceRef     string   `json:"traceRef"`
	SpanRef      string   `json:"spanRef"`
	LedgerSeq    int64    `json:"ledgerSeq" minimum:"1" doc:"Ledger sequence number of the current version of the span: opens its event with getLedgerEvent."`
	TraceID      string   `json:"traceId"`
	SpanID       string   `json:"spanId"`
	ParentSpanID *string  `json:"parentSpanId" nullable:"true"`
	Name         string   `json:"name"`
	Kind         string   `json:"kind"`
	ServiceName  *string  `json:"serviceName" nullable:"true"`
	ScopeName    *string  `json:"scopeName" nullable:"true"`
	ScopeVersion *string  `json:"scopeVersion" nullable:"true"`
	StartedAt    *string  `json:"startedAt" nullable:"true" format:"date-time"`
	EndedAt      *string  `json:"endedAt" nullable:"true" format:"date-time"`
	ReceivedAt   string   `json:"receivedAt" format:"date-time"`
	DurationMs   *float64 `json:"durationMs" nullable:"true"`
	Status       string   `json:"status"`
}

// Summary is a trace as the lists show it.
type Summary struct {
	TraceRef       string   `json:"traceRef"`
	TraceID        string   `json:"traceId"`
	FirstStartedAt *string  `json:"firstStartedAt" nullable:"true" format:"date-time"`
	LastEndedAt    *string  `json:"lastEndedAt" nullable:"true" format:"date-time"`
	LastReceivedAt string   `json:"lastReceivedAt" format:"date-time"`
	DurationMs     *float64 `json:"durationMs" nullable:"true"`
	SpanCount      int      `json:"spanCount"`
	ErrorCount     int      `json:"errorCount"`
	RootCount      int      `json:"rootCount"`
	ServiceNames   []string `json:"serviceNames" nullable:"false"`
	// SpanNames are the sorted distinct span names (not the title: see Name).
	SpanNames []string `json:"spanNames" nullable:"false"`
	// Name is the title of the trace: its root span's name, else its earliest span's.
	Name string `json:"name"`
}

// Indexing is where the span projection of a chain stands.
type Indexing struct {
	State string `json:"state" enum:"ready,building"`
}

// WindowOut is the window of a page.
type WindowOut struct {
	From string `json:"from" format:"date-time"`
	To   string `json:"to" format:"date-time"`
}

// SpanPage is a page of spans.
type SpanPage struct {
	Items      []SpanSummary `json:"items" nullable:"false"`
	NextCursor *string       `json:"nextCursor" nullable:"true" minLength:"1"`
	Indexing   Indexing      `json:"indexing"`
	Window     WindowOut     `json:"window"`
}

// SortScopeTraces is the most traces a sort other than newest and oldest orders: the newest ones of the window, by
// their latest receipt.
const SortScopeTraces = 10_000

// SortScope tells how much of the window the sort of a page of traces covered.
type SortScope struct {
	// Limited is true when the sort ordered only some of the traces of the window: the newest Among of them (by the
	// latest receipt; with filters, by the latest receipt of a span that matches), or fewer when Truncated is also true.
	// It is false when the sort ordered every trace of the window, and always for the newest and oldest sorts.
	Limited bool `json:"limited" doc:"The sort ordered only the newest 'among' traces of the window, or fewer when truncated is also true."`
	// Among is the most traces a sort other than newest and oldest orders (SortScopeTraces).
	Among int `json:"among" doc:"The most traces a sort other than newest and oldest orders."`
	// Truncated is true when the read stopped at its row budget. For newest and oldest the page may be shorter than
	// asked: the items are correct and in order, and the cursor continues. For another sort (with Limited) the sort
	// ordered only the traces the budget allowed reading, fewer than Among.
	Truncated bool `json:"truncated" doc:"The read hit its row budget. Newest and oldest: the page may be shorter than asked, nextCursor continues. Other sorts (limited is true too): only the traces read were ordered, fewer than 'among'."`
}

// Page is a page of traces.
type Page struct {
	Items      []Summary `json:"items" nullable:"false"`
	NextCursor *string   `json:"nextCursor" nullable:"true" minLength:"1"`
	Indexing   Indexing  `json:"indexing"`
	Window     WindowOut `json:"window"`
	SortScope  SortScope `json:"sortScope"`
}

// TurnLink is a turn that came from a span of the trace, for the way back.
type TurnLink struct {
	Ref             string  `json:"ref"`
	SpanRef         string  `json:"spanRef"`
	ConversationRef *string `json:"conversationRef" nullable:"true"`
	Seq             *int    `json:"seq" nullable:"true"`
}

// StepLink is a pipeline step that came from a span of the trace.
type StepLink struct {
	SpanRef string  `json:"spanRef"`
	RunRef  string  `json:"runRef"`
	RunName *string `json:"runName" nullable:"true"`
}

// Links are the turns and pipeline steps that came from spans of one trace.
type Links struct {
	Turns []TurnLink `json:"turns" nullable:"false"`
	Steps []StepLink `json:"steps" nullable:"false"`
}

// Detail is one trace with its bounded spans.
type Detail struct {
	Summary            Summary       `json:"summary"`
	Spans              []SpanSummary `json:"spans" nullable:"false"`
	Truncated          bool          `json:"truncated"`
	MissingParentCount int           `json:"missingParentCount"`
	Observation        string        `json:"observation" enum:"observed"`
	Links              Links         `json:"links"`
	// Scores are the current scores of the trace, newest first.
	Scores []scoring.ScoreBody `json:"scores" nullable:"false"`
	// ScoresTruncated is true when the trace has more scores than the ones listed.
	ScoresTruncated bool `json:"scoresTruncated"`
}
