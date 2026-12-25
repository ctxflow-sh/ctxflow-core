package analytics

import (
	"slices"
	"sort"
	"time"
)

// The pure side of the health read: the figures and rows it builds from what the readers return.

const (
	// maxAttention is the rows of "Needs attention" the response carries; the rest is counted in moreAttention.
	maxAttention = 5
	// turnsSparkDays is the days of the turns sparkline.
	turnsSparkDays = 7
	// kpiSparkDays is the most days of the per-day series of the data figures.
	kpiSparkDays = 90
	// maxLastRuns is the pipelines listed by "last run per pipeline"; the rest is counted in `more`.
	maxLastRuns = 5
	dayDuration = 24 * time.Hour
)

// The figures of health that can be "not measured", in display order: the four tiles and three secondary figures.
const (
	figStale             = "stale"
	figMissingRetrieval  = "missing-retrieval"
	figNeverRetrieved    = "never-retrieved"
	figFailedTools       = "failed-tools"
	figFailedRetrievals  = "failed-retrievals"
	figContextDelivered  = "context-delivered"
	figIndexLag          = "index-lag"
	noteNoTurnsInRange   = "No turns in this range"
	noteNoToolCalls      = "No tool calls in this range"
	noteNoRetrievalCalls = "No retrieval, rerank or select calls outside a tool call in this range"
	noteNothingToCount   = "Nothing to count in this range"
)

var healthFigureIDs = []string{figStale, figMissingRetrieval, figNeverRetrieved, figFailedTools, figFailedRetrievals, figContextDelivered, figIndexLag}

// healthFigureLabel is the people-facing name of each figure.
var healthFigureLabel = map[string]string{
	figStale: "Stale context", figMissingRetrieval: "Missing retrieval", figNeverRetrieved: "Never retrieved",
	figFailedTools: "Failed tools", figFailedRetrievals: "Failed retrieval calls", figContextDelivered: "Items per turn",
	figIndexLag: "Lag from source change",
}

// figureRequires are the signals each figure needs: the first missing one that this version collects is its unlock.
var figureRequires = map[string][]Signal{
	figStale:            {SignalRetrievalIDs, SignalSourceReads},
	figMissingRetrieval: {SignalAgentTurns, SignalTools},
	figNeverRetrieved:   {SignalRetrievalIDs, SignalIndexWrites},
	figFailedTools:      {SignalTools},
	figFailedRetrievals: {SignalAgentTurns},
	figContextDelivered: {SignalRetrievalIDs},
	figIndexLag:         {SignalIndexWrites, SignalSourceReads},
}

// windowWhys is why each figure of the turns and calls of a range cannot be shown, nil for one that can.
type windowWhys struct{ noRetrieval, failedTools, failedRetrievals *unavailability }

func windowWhysOf(present map[Signal]bool, hasRetrieval bool) windowWhys {
	return windowWhys{
		noRetrieval:      unavailableWhy([]Signal{SignalAgentTurns, SignalTools}, true, present, hasRetrieval),
		failedTools:      unavailableWhy([]Signal{SignalTools}, false, present, hasRetrieval),
		failedRetrievals: unavailableWhy([]Signal{SignalAgentTurns}, false, present, hasRetrieval),
	}
}

// ratioFigure is a ratio from a numerator and a denominator; nothing to count is unavailable, not 0 %.
func ratioFigure(numerator, denominator int, empty string) Figure[Ratio] {
	if denominator > 0 {
		return available(ratioOf(numerator, denominator))
	}
	return unavailable[Ratio](empty, nil, nil)
}

// mapFigure keeps the status, reason and unlock of a figure and maps its value.
func mapFigure[T, U any](f Figure[T], fn func(T) U) Figure[U] {
	out := Figure[U]{Status: f.Status, Reason: f.Reason, UnlockedBy: f.UnlockedBy, DocsPath: f.DocsPath}
	if f.Value != nil {
		v := fn(*f.Value)
		out.Value = &v
	}
	return out
}

// DeliveredSummary is the headline of the delivered context: items over turns.
type DeliveredSummary struct {
	Chunks  int     `json:"chunks"`
	Turns   int     `json:"turns"`
	PerTurn float64 `json:"perTurn"`
}

// contextDeliveredFigure is the delivered view as the headline; no turn is unavailable.
func contextDeliveredFigure(f Figure[DeliveredContent]) Figure[DeliveredSummary] {
	if f.Status != "unavailable" && f.Value != nil && f.Value.PerTurn == nil {
		return unavailable[DeliveredSummary](noteNoTurnsInRange, nil, nil)
	}
	return mapFigure(f, func(v DeliveredContent) DeliveredSummary {
		per := 0.0
		if v.PerTurn != nil {
			per = *v.PerTurn
		}
		return DeliveredSummary{Chunks: v.Chunks, Turns: v.Turns, PerTurn: per}
	})
}

// Day counts of the series.
type (
	// TurnsDay is the turns of one UTC day.
	TurnsDay struct {
		Day   string `json:"day"`
		Turns int    `json:"turns"`
	}
	// ReceivedDay is the spans and traces received on one UTC day.
	ReceivedDay struct {
		Day    string `json:"day"`
		Spans  int    `json:"spans"`
		Traces int    `json:"traces"`
	}
	// RunsDay is the runs started on one UTC day.
	RunsDay struct {
		Day  string `json:"day"`
		Runs int    `json:"runs"`
	}
	// ArtifactsDay is the artifacts and versions first seen on one UTC day.
	ArtifactsDay struct {
		Day       string `json:"day"`
		Artifacts int    `json:"artifacts"`
		Versions  int    `json:"versions"`
	}
	// FreshnessDay is the turns with an item of known state, and those with a stale one, on one UTC day.
	FreshnessDay struct {
		Day   string `json:"day"`
		Known int    `json:"known"`
		Stale int    `json:"stale"`
	}
)

// IngestReceived is the spans the ledger received in the range per UTC day; a trace counts once, on the day of its
// first span in the range.
type IngestReceived struct {
	Spans  int           `json:"spans"`
	Traces int           `json:"traces"`
	ByDay  []ReceivedDay `json:"byDay"`
}

// KeyLastRejection is the last 401 of a key (the only one kept: there is no count).
type KeyLastRejection struct {
	KeyID   string `json:"keyId"`
	KeyName string `json:"keyName"`
	At      string `json:"at" format:"date-time"`
	Reason  string `json:"reason" enum:"revoked,wrong_secret"`
}

// PipelineLastRun is the newest run of a pipeline name.
type PipelineLastRun struct {
	Name          *string  `json:"name" nullable:"true"`
	RunRef        string   `json:"runRef"`
	StepNames     []string `json:"stepNames"`
	StepNameCount int      `json:"stepNameCount"`
	StartedAt     string   `json:"startedAt"`
	Status        string   `json:"status" enum:"ok,failed,open"`
}

// LastRuns is the newest run of each of the first pipelines, and how many more there are.
type LastRuns struct {
	Runs []PipelineLastRun `json:"runs"`
	More int               `json:"more"`
}

// PipelineRunCounts is the runs started in the range, in total and per UTC day.
type PipelineRunCounts struct {
	Total int       `json:"total"`
	ByDay []RunsDay `json:"byDay"`
}

// RunDuration is the duration (first step start to last step end) of the closed runs of the range.
type RunDuration struct {
	P50Ms float64 `json:"p50Ms"`
	P95Ms float64 `json:"p95Ms"`
	Runs  int     `json:"runs"`
}

// ArtifactKindCount is the new artifacts and new versions of one kind ("" is a plain value).
type ArtifactKindCount struct {
	Kind      string `json:"kind"`
	Artifacts int    `json:"artifacts"`
	Versions  int    `json:"versions"`
}

// ArtifactsCreated is the artifacts and versions first seen in the range: totals per kind and per UTC day.
type ArtifactsCreated struct {
	ByKind []ArtifactKindCount `json:"byKind"`
	ByDay  []ArtifactsDay      `json:"byDay"`
}

// ChunkWrites is the chunk writes (insert, update) and deletes the index events recorded in the range.
type ChunkWrites struct {
	Written int `json:"written"`
	Deleted int `json:"deleted"`
}

// FreshnessTrend is the turns that received an item whose version was already replaced when it was read.
type FreshnessTrend struct {
	Turns Ratio          `json:"turns"`
	ByDay []FreshnessDay `json:"byDay"`
}

// LastReceived is the newest event per side (ISO 8601); nil before the first.
type LastReceived struct {
	Agent     *string
	Ingestion *string
}

// HealthIngest is the ingestion figures of the data side.
type HealthIngest struct {
	Received     Figure[IngestReceived]
	LastReceived LastReceived
	Rejections   Figure[[]KeyLastRejection]
}

// HealthPipelines is the pipeline figures of the data side.
type HealthPipelines struct {
	Runs       Figure[PipelineRunCounts]
	FailedRuns Figure[Ratio]
	NotThrough Figure[int]
	Duration   Figure[RunDuration]
	LastRuns   Figure[LastRuns]
}

// HealthArtifacts is the artifact figures of the data side.
type HealthArtifacts struct {
	Created          Figure[ArtifactsCreated]
	DocumentsUpdated Figure[int]
	Chunks           Figure[ChunkWrites]
}

// HealthData is the data side of health: ingestion, pipelines, artifacts and the freshness of the context.
type HealthData struct {
	Ingest    HealthIngest
	Pipelines HealthPipelines
	Artifacts HealthArtifacts
	Freshness Figure[FreshnessTrend]
}

// AttentionItem is one "Needs attention" row; Kind says which fields are set.
type AttentionItem struct {
	Kind string
	// failed_tool
	Tool    string
	Calls   int
	TurnRef string
	// stale_document, deleted_still_indexed
	DocumentRef string
	SourceTitle *string
	Deleted     bool
	Turns       int
	Chunks      int
	// no_retrieval
	Agent AgentRef
	// stopped_signal
	Signal  string
	Name    string
	DaysAgo int
}

// attentionRank is the tone rank of a row: red first, then amber rows by kind.
var attentionRank = map[string]int{"failed_tool": 0, "stale_document": 1, "no_retrieval": 2, "deleted_still_indexed": 3, "stopped_signal": 4}

// NotMeasured is a figure health cannot measure, and the signal that would unlock it.
type NotMeasured struct {
	Figure   string  `json:"figure"`
	Label    string  `json:"label"`
	Signal   string  `json:"signal" enum:"agent-turns,identity,tools,retrieval-ids,item-metadata,item-hash,usage,ingestion,index-writes,source-reads,target-system"`
	DocsPath *string `json:"docsPath" nullable:"true"`
}

// HealthTiles are the four primary tiles.
type HealthTiles struct {
	Stale, MissingRetrieval, NeverRetrieved, FailedTools Figure[Ratio]
}

// DataReceived is the signals active over the signals this version collects.
type DataReceived struct {
	Active    int `json:"active"`
	Collected int `json:"collected"`
}

// HealthSummary is the response of the health read.
type HealthSummary struct {
	EnvironmentID    string
	From, To         string
	Turns            int
	LastTurnAt       *string
	Tiles            HealthTiles
	TurnsByDay       []TurnsDay
	FailedRetrievals Figure[Ratio]
	ContextDelivered Figure[DeliveredSummary]
	IndexLag         Figure[IndexLag]
	DataReceived     DataReceived
	Attention        []AttentionItem
	MoreAttention    int
	NotMeasured      []NotMeasured
	Data             HealthData
}

// dayStart is the UTC midnight of the day of t.
func dayStart(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

// seriesDays are the days of the series, oldest first: from the day the range starts to the day it ends, at most
// kpiSparkDays (the last ones).
func seriesDays(from, to time.Time) []string {
	last := dayStart(to.Add(-time.Millisecond))
	first := dayStart(from)
	length := int(last.Sub(first)/dayDuration) + 1
	length = min(kpiSparkDays, max(1, length))
	out := make([]string, length)
	for i := range out {
		out[i] = last.Add(-time.Duration(length-1-i) * dayDuration).Format("2006-01-02")
	}
	return out
}

// percentile is the p (0..1) of sorted, linear between the two nearest values (as percentile_cont).
func percentile(sorted []float64, p float64) float64 {
	at := float64(len(sorted)-1) * p
	low, high := int(at), int(at)
	if float64(low) < at {
		high = low + 1
	}
	return sorted[low] + (sorted[high]-sorted[low])*(at-float64(low))
}

// notMeasuredOf is the figures that are unavailable for a signal this version collects, with that signal.
func notMeasuredOf(unavailableFigures map[string]bool, present map[Signal]bool) []NotMeasured {
	out := []NotMeasured{}
	for _, id := range healthFigureIDs {
		if !unavailableFigures[id] {
			continue
		}
		for _, s := range figureRequires[id] {
			if !present[s] && isCollected(s) {
				out = append(out, NotMeasured{Figure: id, Label: healthFigureLabel[id], Signal: string(s), DocsPath: signalGuidePath(s)})
				break
			}
		}
	}
	return out
}

// isCollected is whether this version collects the signal.
func isCollected(s Signal) bool {
	for _, c := range capSignals {
		if c.id == s {
			return c.collected
		}
	}
	return false
}

// sortAttention orders the rows by tone rank, keeping the order inside a kind.
func sortAttention(items []AttentionItem) {
	sort.SliceStable(items, func(i, j int) bool { return attentionRank[items[i].Kind] < attentionRank[items[j].Kind] })
}

// newestEvent is the newest lastSeen among the signals of the capabilities; nil when none was ever seen.
func newestEvent(signals []SignalCapability, among ...Signal) *string {
	var newest *string
	var newestAt time.Time
	for _, s := range signals {
		if s.LastSeen == nil || !hasSignal(among, Signal(s.Signal)) {
			continue
		}
		at := parseISO(*s.LastSeen)
		if newest == nil || at.After(newestAt) {
			newest, newestAt = s.LastSeen, at
		}
	}
	return newest
}

func hasSignal(list []Signal, s Signal) bool {
	return slices.Contains(list, s)
}

// lastEventBySide is the newest event of each side: the agent (agent turns) and the ingestion (index writes, source reads).
func lastEventBySide(signals []SignalCapability) LastReceived {
	return LastReceived{Agent: newestEvent(signals, SignalAgentTurns), Ingestion: newestEvent(signals, SignalIndexWrites, SignalSourceReads)}
}

// activeCollected is the signals active over the signals this version collects.
func activeCollected(signals []SignalCapability) DataReceived {
	var out DataReceived
	for _, s := range signals {
		if s.Collected {
			out.Collected++
			if s.State == "active" {
				out.Active++
			}
		}
	}
	return out
}

// indexWritesUnlock is the integration that unlocks the index writes.
var indexWritesUnlock = signalCatalog[SignalIndexWrites].name + ": " + signalCatalog[SignalIndexWrites].unlockedBy
