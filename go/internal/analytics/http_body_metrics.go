package analytics

import (
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/slicesx"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

// The wire shape of the metrics response (`environmentMetricsSchema` and `staleContextCoverageSchema` of the contract).

// StaleContextUnknownBody is a group of retrieved items with no source state, by reason.
type StaleContextUnknownBody struct {
	ReasonCode string `json:"reasonCode" enum:"source_deleted,chunk_deleted,hash_mismatch,hash_match,version_mismatch,version_match,not_verifiable,content_mismatch,hash_ambiguous,within_poll_window,resync_gap,multiple_sources,multiple_indexes,no_source_id,no_item_hash,source_not_observed,source_level_versions_only,no_published_hash,no_source_signal,no_retrieval_time"`
	Reason     string `json:"reason"`
	Count      int    `json:"count"`
	// UnlockedBy is the integration that turns the reason into a known state; null when none does.
	UnlockedBy *string `json:"unlockedBy" nullable:"true"`
}

// StaleContextLevelsBody is the known items by the level of the source observation that decided.
type StaleContextLevelsBody struct {
	VersionsOnly  int `json:"versionsOnly"`
	ContentHashes int `json:"contentHashes"`
}

// StaleContextSourcesBody is the sources with at least one known item, over the sources the retrieved items name.
type StaleContextSourcesBody struct {
	Known     int `json:"known"`
	Retrieved int `json:"retrieved"`
}

// StaleContextCoverageBody is how much of the stale context is known in a slice, apart from the rate.
type StaleContextCoverageBody struct {
	// Total is the retrieved items in the slice, one per (turn, item_ref).
	Total int `json:"total"`
	// Known is the items whose state is current or stale.
	Known int `json:"known"`
	// Ambiguous is the items in doubt (poll window, resync gap, several sources or indexes).
	Ambiguous    int                       `json:"ambiguous"`
	Unknown      []StaleContextUnknownBody `json:"unknown"`
	KnownByLevel StaleContextLevelsBody    `json:"knownByLevel"`
	Sources      StaleContextSourcesBody   `json:"sources"`
	// Truncated is true when the slice held more items than the read evaluates: the newest ones are counted.
	Truncated bool `json:"truncated"`
}

// MetricResultBody is one metric as a numerator and a denominator.
type MetricResultBody struct {
	ID          string                                 `json:"id" enum:"retrievals-with-ids,tool-calls-linked,turns-rebuilt,stale-context"`
	Label       string                                 `json:"label"`
	Unit        string                                 `json:"unit"`
	Definition  string                                 `json:"definition"`
	Status      string                                 `json:"status" enum:"available,partial,unavailable" doc:"available: every counted unit has a known state. partial: the figures cover the known units only (see coverage). unavailable: a signal it needs is missing, or no unit is known (see reason); the figures are then null, never 0."`
	Numerator   *int                                   `json:"numerator" nullable:"true"`
	Denominator *int                                   `json:"denominator" nullable:"true"`
	Ratio       *float64                               `json:"ratio" nullable:"true" doc:"Null when the denominator is 0 or the metric is unavailable."`
	Reason      *string                                `json:"reason" nullable:"true" doc:"Why the metric is unavailable or partial, or why a ratio is missing; null otherwise."`
	UnlockedBy  *string                                `json:"unlockedBy" nullable:"true" doc:"The integration that unlocks the metric (or its missing part); null when none helps or nothing is missing."`
	Coverage    api.Nullable[StaleContextCoverageBody] `json:"coverage" doc:"What is known and what is not (stale context only); null for the metrics that count every unit."`
}

// MetricsRangeBody is the filters applied (ISO 8601 times, event time of the turn).
type MetricsRangeBody struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// EnvironmentMetricsBody is the response of the metrics of an environment.
type EnvironmentMetricsBody struct {
	EnvironmentID string             `json:"environmentId"`
	Range         MetricsRangeBody   `json:"range"`
	AgentID       *string            `json:"agentId" nullable:"true" doc:"The agent filter as given (the agent's id); null when none."`
	Metrics       []MetricResultBody `json:"metrics"`
}

func staleContextCoverageBody(c StaleContextCoverage) StaleContextCoverageBody {
	unknown := slicesx.Map(c.Unknown, func(u StaleContextUnknown) StaleContextUnknownBody { return StaleContextUnknownBody(u) })
	return StaleContextCoverageBody{
		Total: c.Total, Known: c.Known, Ambiguous: c.Ambiguous, Unknown: unknown,
		KnownByLevel: StaleContextLevelsBody{VersionsOnly: c.KnownVersionsOnly, ContentHashes: c.KnownContentHashes},
		Sources:      StaleContextSourcesBody{Known: c.SourcesKnown, Retrieved: c.SourcesRetrieved}, Truncated: c.Truncated,
	}
}

func metricResultBody(m MetricResult) MetricResultBody {
	b := MetricResultBody{
		ID: m.ID, Label: m.Label, Unit: m.Unit, Definition: m.Definition, Status: m.Status, Numerator: m.Numerator,
		Denominator: m.Denominator, Ratio: m.Ratio, Reason: m.Reason, UnlockedBy: m.UnlockedBy,
	}
	if m.Coverage != nil {
		b.Coverage = api.Some(staleContextCoverageBody(*m.Coverage))
	}
	return b
}

func environmentMetricsBody(e EnvironmentMetrics) EnvironmentMetricsBody {
	b := EnvironmentMetricsBody{
		EnvironmentID: e.EnvironmentID, Range: MetricsRangeBody{From: wire.ISO(e.Query.From), To: wire.ISO(e.Query.To)},
		Metrics: make([]MetricResultBody, len(e.Metrics)),
	}
	b.AgentID = e.Query.Agent
	for i, m := range e.Metrics {
		b.Metrics[i] = metricResultBody(m)
	}
	return b
}
