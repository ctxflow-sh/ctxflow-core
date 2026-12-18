package analytics

import (
	"context"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
)

// The contract between the lineage engine and the readers that use it (omissions, metrics, health). This file is the
// agreed seam: the engine replaces the bodies, the names, fields and signatures stay.

// C6Scope is a slice of the environment: a window on the arrival of the tool spans (nil means unbounded) and an agent.
type C6Scope struct {
	From, To *time.Time
	Agent    *string
}

// C6Options says which extras of the aggregate the caller wants.
type C6Options struct {
	// StaleSources is the most stale sources to list; nil when not asked for.
	StaleSources *int
	TurnCounts   bool
	StaleTurns   bool
}

// C6Unknown is a group of items with no state, by reason.
type C6Unknown struct {
	ReasonCode string
	Reason     string
	Count      int
	UnlockedBy *string
}

// C6Coverage is what C6 knows and what it does not (the twin of `C6Coverage` of shared/lineage.ts).
type C6Coverage struct {
	Total, Known, Ambiguous int
	Unknown                 []C6Unknown
	KnownN1, KnownN2        int
	SourcesKnown            int
	SourcesRetrieved        int
	Truncated               bool
}

// StaleSource is a source served stale in the slice.
type StaleSource struct {
	SourceID string
	Turns    int
	Deleted  bool
}

// C6TurnDay is the turns of one UTC day with an item of known state, and those with a stale one.
type C6TurnDay struct {
	Day          string
	Known, Stale int
}

// C6Aggregate is C6 over a slice.
type C6Aggregate struct {
	Stale, Current int
	Coverage       C6Coverage
	// StaleSources is the sources served stale, most turns first, at most the asked number; nil when not asked for.
	StaleSources      []StaleSource
	StaleSourcesTotal int
	// TurnCounts: the turns with an item of known state and those with a stale one; nil when not asked for.
	TurnsKnown, TurnsStale int
	TurnDays               []C6TurnDay
	HasTurnCounts          bool
	// StaleTurns is the trace ids with a stale item; nil when not asked for.
	StaleTurns []string
}

// c6Aggregate is C6 of the retrieved items of the slice, one per (turn, item), the turn being the trace.
func c6Aggregate(ctx context.Context, tx db.TenantTx, env db.Environment, scope C6Scope, opts C6Options) (C6Aggregate, error) {
	return aggregateC6(ctx, tx, env, scope, opts, nil)
}

// c6Availability is why C6 cannot be shown in the scope, or nil when some retrieved item has a known state.
func c6Availability(ctx context.Context, tx db.TenantTx, env db.Environment, scope C6Scope) (*why, error) {
	return availabilityOfC6(ctx, tx, env, scope)
}

// LineageItem is a retrieved item as the engine judges it.
type LineageItem struct {
	Kind       string
	ItemRef    string
	Verifiable bool
	Declared   map[string]string
	// T is the retrieval start in microseconds; nil when neither the call nor the turn has one.
	T       *int64
	TOrigin *string
}

// Verdict is the lineage verdict of an item: C4 validity of the chunk in the index and C6 state of its source, each with
// its reason, and the events behind them.
type Verdict struct {
	// Validity is the C4 validity: valid, not_valid, unknown or ambiguous.
	Validity           string
	ValidityReasonCode string
	SourceState        string // current, stale, unknown, ambiguous
	SourceReasonCode   string
	// PublishedHash, PublishedVersion and PublishedLevel are what the source that decides published at the retrieval; nil
	// when none.
	PublishedHash, PublishedVersion, PublishedLevel *string
	// SourceName is the writer of the source that decides.
	SourceName *string
	// HashOrigin is `span` when the item declared its hash, `index-c1` when an index gave it, else nil.
	HashOrigin *string
	Confidence string // verified, observed, unresolved
	IndexNames []string
	// IndexEventSeqs and SourceEventSeqs are the ledger seqs of the index and source events that decide.
	IndexEventSeqs, SourceEventSeqs []int64
	// IndexEvidenceSeqs and SourceEvidenceSeqs are the ledger seqs of the spans behind the verdict.
	IndexEvidenceSeqs, SourceEvidenceSeqs []int64
	// EvidenceSeqs are the ledger seqs of the index and source events behind the verdict (index first, then source).
	EvidenceSeqs []int64
}

// ItemSubject is what the verdict read about an item.
type ItemSubject struct {
	// Kind is chunk, record, resource, unverifiable, content_mismatch or hash_ambiguous.
	Kind    string
	ItemRef string
	// SourceID is the source as the item declares it, else the one an index event of the chunk gave; SourceKey its bounded
	// key (the id the source events carry).
	SourceID, SourceKey *string
	// SpanHash and SpanVersion are `ctxflow.source_hash` and `ctxflow.source_version` as the item declares them.
	SpanHash, SpanVersion *string
	T                     *int64
}

// SourceEvent is the newest event of the source of an item, any time.
type SourceEvent struct {
	Seq        int64
	SourceName string
	Op         string // update, delete
	Level      string // N1, N2
	// ObservedAt is in microseconds.
	ObservedAt int64
	SourceHash *string
	Version    *string
}

// EvaluatedItem is one judged item.
type EvaluatedItem struct {
	Subject ItemSubject
	Verdict Verdict
	// Latest is the newest source event of its source (context, not a verdict); nil when the source was never observed.
	Latest *SourceEvent
}

// evaluateItems is the verdicts of the items, with the events read once for all of them.
func evaluateItems(ctx context.Context, tx db.TenantTx, env db.Environment, items []LineageItem) ([]EvaluatedItem, error) {
	return evaluateWith(ctx, tx, env, items, nil)
}

// The entry points the omissions and health readers call. The compiler pins their signatures here.
var (
	_ = evaluateItems
	_ = c6Availability
)
