package analytics

import (
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

// The wire shape of the metrics response (`environmentMetricsSchema` and `c6CoverageSchema` of the contract).

// C6UnknownBody is a group of retrieved items with no source state, by reason.
type C6UnknownBody struct {
	ReasonCode string `json:"reasonCode" enum:"source_deleted,chunk_deleted,hash_mismatch,hash_match,version_mismatch,version_match,not_verifiable,content_mismatch,hash_ambiguous,within_poll_window,resync_gap,multiple_sources,multiple_indexes,no_source_id,no_item_hash,source_not_observed,source_level_n1,no_published_hash,no_source_signal,no_retrieval_time"`
	Reason     string `json:"reason"`
	Count      int    `json:"count"`
	// UnlockedBy is the integration that turns the reason into a known state; null when none does.
	UnlockedBy *string `json:"unlockedBy" nullable:"true"`
}

// C6LevelsBody is the known items by the level of the source observation that decided.
type C6LevelsBody struct {
	N1 int `json:"N1"`
	N2 int `json:"N2"`
}

// C6SourcesBody is the sources with at least one known item, over the sources the retrieved items name.
type C6SourcesBody struct {
	Known     int `json:"known"`
	Retrieved int `json:"retrieved"`
}

// C6CoverageBody is how much of C6 is known in a slice, apart from the rate.
type C6CoverageBody struct {
	// Total is the retrieved items in the slice, one per (turn, item_ref).
	Total int `json:"total"`
	// Known is the items whose state is current or stale.
	Known int `json:"known"`
	// Ambiguous is the items in doubt (poll window, resync gap, several sources or indexes).
	Ambiguous    int             `json:"ambiguous"`
	Unknown      []C6UnknownBody `json:"unknown"`
	KnownByLevel C6LevelsBody    `json:"knownByLevel"`
	Sources      C6SourcesBody   `json:"sources"`
	// Truncated is true when the slice held more items than the read evaluates: the newest ones are counted.
	Truncated bool `json:"truncated"`
}

// MetricResultBody is one metric as a numerator and a denominator.
type MetricResultBody struct {
	ID          string                       `json:"id" enum:"M3,M4,M5,C6"`
	Label       string                       `json:"label"`
	Unit        string                       `json:"unit"`
	Definition  string                       `json:"definition"`
	Status      string                       `json:"status" enum:"available,partial,unavailable" doc:"available: every counted unit has a known state. partial: the figures cover the known units only (see coverage). unavailable: a signal it needs is missing, or no unit is known (see reason); the figures are then null, never 0."`
	Numerator   *int                         `json:"numerator" nullable:"true"`
	Denominator *int                         `json:"denominator" nullable:"true"`
	Ratio       *float64                     `json:"ratio" nullable:"true" doc:"Null when the denominator is 0 or the metric is unavailable."`
	Reason      *string                      `json:"reason" nullable:"true" doc:"Why the metric is unavailable or partial, or why a ratio is missing; null otherwise."`
	UnlockedBy  *string                      `json:"unlockedBy" nullable:"true" doc:"The integration that unlocks the metric (or its missing part); null when none helps or nothing is missing."`
	Coverage    api.Nullable[C6CoverageBody] `json:"coverage" doc:"What is known and what is not (C6 only); null for the metrics that count every unit."`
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

func c6CoverageBody(c C6Coverage) C6CoverageBody {
	unknown := make([]C6UnknownBody, len(c.Unknown))
	for i, u := range c.Unknown {
		unknown[i] = C6UnknownBody(u)
	}
	return C6CoverageBody{
		Total: c.Total, Known: c.Known, Ambiguous: c.Ambiguous, Unknown: unknown,
		KnownByLevel: C6LevelsBody{N1: c.KnownN1, N2: c.KnownN2},
		Sources:      C6SourcesBody{Known: c.SourcesKnown, Retrieved: c.SourcesRetrieved}, Truncated: c.Truncated,
	}
}

func metricResultBody(m MetricResult) MetricResultBody {
	b := MetricResultBody{
		ID: m.ID, Label: m.Label, Unit: m.Unit, Definition: m.Definition, Status: m.Status, Numerator: m.Numerator,
		Denominator: m.Denominator, Ratio: m.Ratio, Reason: m.Reason, UnlockedBy: m.UnlockedBy,
	}
	if m.Coverage != nil {
		b.Coverage = api.Some(c6CoverageBody(*m.Coverage))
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
