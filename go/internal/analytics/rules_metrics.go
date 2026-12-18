package analytics

import (
	"fmt"
	"strings"
)

// The metrics of an environment (retrievals with ids, tool calls linked, turns rebuilt and stale context) as numerator and denominator.

// metricIDs are the metrics, in the order the API lists them.
const (
	metricRetrievalsWithIDs = "retrievals-with-ids"
	metricToolCallsLinked   = "tool-calls-linked"
	metricTurnsRebuilt      = "turns-rebuilt"
	metricStaleContext      = "stale-context"
)

var metricIDs = []string{metricRetrievalsWithIDs, metricToolCallsLinked, metricTurnsRebuilt, metricStaleContext}

// metricSpec is what a metric is: its text, the unit of its numerator and denominator, and the signals it needs.
type metricSpec struct {
	label, unit, definition string
	// requires are the signals that must be present in the environment; else the metric is unavailable.
	requires []Signal
	// emptyReason is why the denominator is 0; the generic text names the filters.
	emptyReason string
	// needsRetrieval: the environment must have recorded retrieval calls (a real 0 of N when none has ids).
	needsRetrieval bool
}

// metricCatalog is the catalog of the metrics.
var metricCatalog = map[string]metricSpec{
	metricRetrievalsWithIDs: {
		label: "Retrievals with IDs", unit: "retrieval calls and record reads",
		definition: "Retrieval calls and record reads that returned at least one item with an id, over all of them. A client and a server call of one " +
			"retrieval count once and their items may be on either.",
		needsRetrieval: true,
	},
	metricToolCallsLinked: {
		label: "Tool calls linked", unit: "tool calls",
		definition: "Tool calls seen by the server (a client and server pair counts once; a tool that returns retrieved items is a tool call) whose " +
			"turn names a conversation and a user, over all of them.",
		requires:    []Signal{SignalIdentity, SignalTools},
		emptyReason: "No server tool calls seen. Tools that run inside the agent have no server span, so there is nothing to attribute.",
	},
	metricTurnsRebuilt: {
		label: "Turns rebuilt", unit: "turns",
		definition: "Agent turns whose remote client tool calls (span kind CLIENT, MCP or RPC) all have a server twin and whose context items are " +
			"all resolved, over all agent turns. In-process tools need no twin.",
		requires: []Signal{SignalAgentTurns, SignalTools},
	},
	metricStaleContext: {
		label: "Stale context", unit: "retrieved items",
		definition: "Retrieved items (one per turn and item) whose source was deleted or had another hash than the item when it was retrieved " +
			"(stale), over the items whose source state is known (current or stale). Items with an unknown or ambiguous state are left out and " +
			"reported apart in `coverage`: they are never counted as current or as stale. The state is computed at read time from the index " +
			"writes and source reads.",
		requires: []Signal{SignalRetrievalIDs, SignalSourceReads},
	},
}

// emptyMetricReason is why a ratio is missing when the denominator is 0 and the metric names no reason of its own.
const emptyMetricReason = "Nothing to count for these filters"

// MetricsQuery is the slice of an environment the metrics read: `from` inclusive and `to` exclusive on the arrival of the
// spans, and the agent (nil for every agent).
type MetricsQuery struct {
	Range
	// Agent is the agent id; nil for every agent.
	Agent *string
}

// MetricResult is one metric as a numerator and a denominator; the ratio is a convenience, never the only figure.
type MetricResult struct {
	ID, Label, Unit, Definition string
	// Status is available (every counted unit has a known state), partial (the figures cover the known units only: see
	// Coverage) or unavailable (a signal it needs is missing, or no unit is known: the figures are nil, never 0).
	Status                 string
	Numerator, Denominator *int
	// Ratio is nil when the denominator is 0 or the metric is unavailable.
	Ratio      *float64
	Reason     *string
	UnlockedBy *string
	// Coverage is what is known and what is not (stale context only).
	Coverage *StaleContextCoverage
}

// EnvironmentMetrics is the metrics of an environment over a slice.
type EnvironmentMetrics struct {
	EnvironmentID string
	Query         MetricsQuery
	Metrics       []MetricResult
}

// agentOf is the agent of the query, "" for none.
func (q MetricsQuery) agentOf() string {
	if q.Agent == nil {
		return ""
	}
	return *q.Agent
}

// metricSum is a numerator and a denominator.
type metricSum struct{ numerator, denominator int }

// metricBase is the part of a result that does not depend on the data.
func metricBase(id string) MetricResult {
	spec := metricCatalog[id]
	return MetricResult{ID: id, Label: spec.label, Unit: spec.unit, Definition: spec.definition}
}

// unavailableMetric is the result of a metric that cannot be computed: no figures, never 0.
func unavailableMetric(base MetricResult, w unavailability, coverage *StaleContextCoverage) MetricResult {
	base.Status, base.Reason, base.UnlockedBy, base.Coverage = "unavailable", &w.reason, w.unlockedBy, coverage
	return base
}

// countedMetric is the result of a metric that counts every unit: retrievals with ids, tool calls linked and turns rebuilt.
func countedMetric(base MetricResult, sum metricSum) (MetricResult, error) {
	if sum.numerator > sum.denominator {
		return MetricResult{}, fmt.Errorf("metric %s: numerator %d above denominator %d", base.ID, sum.numerator, sum.denominator)
	}
	base.Status, base.Numerator, base.Denominator = "available", &sum.numerator, &sum.denominator
	if sum.denominator == 0 {
		reason := emptyMetricReason
		if r := metricCatalog[base.ID].emptyReason; r != "" {
			reason = r
		}
		base.Reason = &reason
		return base, nil
	}
	ratio := float64(sum.numerator) / float64(sum.denominator)
	base.Ratio = &ratio
	return base, nil
}

// staleContextMetric is the stale context metric: stale items over the items whose source state is known. Partial when some items are unknown or
// ambiguous (they are in the coverage, never in the figures); unavailable when none is known.
func staleContextMetric(base MetricResult, agg StaleContextAggregate) MetricResult {
	cov := agg.Coverage
	if w := staleContextUnavailable(cov); w != nil {
		return unavailableMetric(base, *w, &cov)
	}
	denominator := agg.Stale + agg.Current
	ratio := float64(agg.Stale) / float64(denominator)
	left := cov.Total - cov.Known
	base.Status, base.Numerator, base.Denominator, base.Ratio, base.Coverage = "available", &agg.Stale, &denominator, &ratio, &cov
	if left != 0 || cov.Truncated {
		base.Status = "partial"
	}
	var notes []string
	if left != 0 {
		unknown := 0
		for _, u := range cov.Unknown {
			unknown += u.Count
		}
		notes = append(notes, fmt.Sprintf("The source state is known for %d of %d items (%d unknown, %d ambiguous)", cov.Known, cov.Total, unknown, cov.Ambiguous))
	}
	if cov.Truncated {
		notes = append(notes, fmt.Sprintf("The range holds more retrieved items than the stale-context check evaluates: only the newest %d are counted", cov.Total))
	}
	if len(notes) > 0 {
		reason := strings.Join(notes, ". ")
		base.Reason = &reason
	}
	if len(cov.Unknown) > 0 {
		base.UnlockedBy = cov.Unknown[0].UnlockedBy
	}
	return base
}

// wantsMetric is whether id is among only (all when only is empty).
func wantsMetric(only []string, id string) bool {
	if len(only) == 0 {
		return true
	}
	for _, o := range only {
		if o == id {
			return true
		}
	}
	return false
}

// wantsCountedMetric is whether one of retrievals with ids, tool calls linked and turns rebuilt is among only (all when only is empty).
func wantsCountedMetric(only []string) bool {
	for _, id := range metricIDs {
		if id != metricStaleContext && wantsMetric(only, id) {
			return true
		}
	}
	return false
}
