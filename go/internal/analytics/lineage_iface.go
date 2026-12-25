package analytics

import (
	"context"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
)

// The contract between the lineage engine and the readers that use it (omissions, metrics, health). This file is the
// agreed seam: the engine replaces the bodies, the names, fields and signatures stay.

// StaleContextScope is a slice of the environment: a window on the arrival of the tool spans (nil means unbounded) and an agent.
type StaleContextScope struct {
	From, To *time.Time
	Agent    *string
}

// StaleContextOptions says which extras of the aggregate the caller wants.
type StaleContextOptions struct {
	// StaleSources is the most stale sources to list; nil when not asked for.
	StaleSources *int
	TurnCounts   bool
	ItemDays     bool
	StaleTurns   bool
}

// StaleContextUnknown is a group of items with no state, by reason.
type StaleContextUnknown struct {
	ReasonCode string
	Reason     string
	Count      int
	UnlockedBy *string
}

// StaleContextCoverage is what the stale context metric knows and what it does not.
type StaleContextCoverage struct {
	Total, Known, Ambiguous               int
	Unknown                               []StaleContextUnknown
	KnownVersionsOnly, KnownContentHashes int
	SourcesKnown                          int
	SourcesRetrieved                      int
	Truncated                             bool
}

// StaleSource is a source served stale in the slice.
type StaleSource struct {
	SourceID string
	Turns    int
	Deleted  bool
}

// StaleContextTurnDay is the turns of one UTC day with an item of known state, and those with a stale one.
type StaleContextTurnDay struct {
	Day          string
	Known, Stale int
}

// StaleContextItemDay is the items of one UTC day with a known state, and the stale ones.
type StaleContextItemDay struct {
	Day          string
	Known, Stale int
}

// StaleContextAggregate is the stale context of a slice.
type StaleContextAggregate struct {
	Stale, Current int
	Coverage       StaleContextCoverage
	// StaleSources is the sources served stale, most turns first, at most the asked number; nil when not asked for.
	StaleSources      []StaleSource
	StaleSourcesTotal int
	// TurnCounts: the turns with an item of known state and those with a stale one; nil when not asked for.
	TurnsKnown, TurnsStale int
	TurnDays               []StaleContextTurnDay
	HasTurnCounts          bool
	// ItemDays is the items per day their retrieval call started, oldest first; nil when not asked for.
	ItemDays []StaleContextItemDay
	// UnevaluatedUntil is, when the coverage is truncated, the latest time of what was not evaluated: every later day is
	// evaluated in full. Nil when not truncated or when no time tells.
	UnevaluatedUntil *time.Time
	// StaleTurns is the trace ids with a stale item; nil when not asked for.
	StaleTurns []string
}

// staleContextAggregate is the stale context of the retrieved items of the slice, one per (turn, item), the turn being the trace.
func staleContextAggregate(ctx context.Context, tx db.TenantTx, env db.Environment, scope StaleContextScope, opts StaleContextOptions) (StaleContextAggregate, error) {
	return aggregateStaleContext(ctx, tx, env, scope, opts, nil)
}

// staleContextAvailability is why stale context cannot be shown in the scope, or nil when some retrieved item has a known state.
func staleContextAvailability(ctx context.Context, tx db.TenantTx, env db.Environment, scope StaleContextScope) (*unavailability, error) {
	return availabilityOfStaleContext(ctx, tx, env, scope)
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

// Verdict is the lineage verdict of an item: validity of the chunk in the index and state of its source, each with
// its reason, and the events behind them.
type Verdict struct {
	// Validity is the chunk validity: valid, not_valid, unknown or ambiguous.
	Validity           string
	ValidityReasonCode string
	SourceState        string // current, stale, unknown, ambiguous
	SourceReasonCode   string
	// PublishedHash, PublishedVersion and PublishedLevel are what the source that decides published at the retrieval; nil
	// when none.
	PublishedHash, PublishedVersion, PublishedLevel *string
	// SourceName is the writer of the source that decides.
	SourceName *string
	// HashOrigin is `span` when the item declared its hash, `index` when an index gave it, else nil.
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
	Level      string // versions-only, content-hashes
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
