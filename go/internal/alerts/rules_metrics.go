package alerts

import (
	"slices"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
)

// The catalogue of what a rule can watch. A new metric of a family is a new entry here; a new family is an entry and
// its reader. Neither changes the API or the database.

// The families: the rules of one family over the same window of an environment share one reading.
const (
	familyTurns      = "turns"
	familyModelCalls = "model_calls"
	familyTools      = "tools"
	familyOmissions  = "omissions"
	familyIngest     = "ingest"
	familySilence    = "silence"
	familyPipelines  = "pipelines"
	familyKeys       = "keys"
)

// The stats of a metric.
const (
	statCount   = "count"
	statAvg     = "avg"
	statP95     = "p95"
	statP99     = "p99"
	statMax     = "max"
	statSum     = "sum"
	statIn      = "in"
	statOut     = "out"
	statRatio   = "ratio"
	statMinutes = "minutes"
)

var (
	countStats   = []string{statCount}
	latencyStats = []string{statAvg, statP95, statP99, statMax}
	tokenStats   = []string{statSum, statIn, statOut}
	rateStats    = []string{statCount, statRatio}
	// sampled are the stats that say nothing over too few units: a rule asks for minSamples of them.
	sampled = []string{statAvg, statP95, statP99, statMax, statRatio}
)

// Metric is one thing a rule can watch.
type Metric struct {
	ID, Family, Unit, Label string
	Stats                   []string
}

// UsesMinSamples is whether some stat of the metric holds only over enough samples.
func (m Metric) UsesMinSamples() bool {
	return slices.ContainsFunc(m.Stats, isSampled)
}

const (
	metricTurnCount     = "turns.count"
	metricTurnLatency   = "turns.latency"
	metricCallCount     = "model_calls.count"
	metricCallLatency   = "model_calls.latency"
	metricCallTokens    = "model_calls.tokens"
	metricToolCalls     = "tools.calls"
	metricToolFailures  = "tools.failures"
	metricToolLatency   = "tools.latency"
	metricIngestLag     = "ingest.lag"
	metricIngestSilence = "ingest.silence"
	metricFailedRuns    = "pipelines.failed_runs"
	metricRejectedKeys  = "keys.rejected"
)

// kindStaleContext is the omission that is judged from the lineage of the retrieved items.
const kindStaleContext = "stale_context"

// omissionKinds are the kinds of omission, each one a metric "omissions.<kind>".
var omissionKinds = []struct{ kind, label string }{
	{"no_retrieval", "Turns without retrieval"},
	{"tool_failed", "Failed tool calls"},
	{"retrieval_failed", "Failed retrievals"},
	{kindStaleContext, "Context from a stale source"},
}

func omissionMetric(kind string) string { return familyOmissions + "." + kind }

var catalogue = buildCatalogue()

func buildCatalogue() []Metric {
	out := []Metric{
		{metricTurnCount, familyTurns, "turns", "Agent turns", countStats},
		{metricTurnLatency, familyTurns, "ms", "Turn latency", latencyStats},
		{metricCallCount, familyModelCalls, "calls", "Model calls", countStats},
		{metricCallLatency, familyModelCalls, "ms", "Model call latency", latencyStats},
		{metricCallTokens, familyModelCalls, "tokens", "Model tokens", tokenStats},
		{metricToolCalls, familyTools, "calls", "Tool calls", countStats},
		{metricToolFailures, familyTools, "calls", "Failed tool calls (ratio: of all tool calls)", rateStats},
		{metricToolLatency, familyTools, "ms", "Tool call latency", latencyStats},
	}
	for _, k := range omissionKinds {
		out = append(out, Metric{omissionMetric(k.kind), familyOmissions, "omissions", k.label + " (ratio: per turn)", rateStats})
	}
	return append(out,
		Metric{metricIngestLag, familyIngest, "ms", "Ingest lag", latencyStats},
		Metric{metricIngestSilence, familySilence, "minutes", "Time since the last received span", []string{statMinutes}},
		Metric{metricFailedRuns, familyPipelines, "runs", "Failed pipeline runs", countStats},
		Metric{metricRejectedKeys, familyKeys, "keys", "Rejected API keys", countStats},
	)
}

// Metrics is the catalogue, in the order it is listed.
func Metrics() []Metric { return slices.Clone(catalogue) }

func findMetric(id string) (Metric, bool) {
	i := slices.IndexFunc(catalogue, func(m Metric) bool { return m.ID == id })
	if i < 0 {
		return Metric{}, false
	}
	return catalogue[i], true
}

// metricOf is the metric of a condition; VALIDATION when the catalogue has no such metric or the metric no such stat.
func metricOf(metric, stat string) (Metric, error) {
	m, ok := findMetric(metric)
	if !ok {
		return Metric{}, invalid("metric", "unknown metric")
	}
	if !slices.Contains(m.Stats, stat) {
		return Metric{}, invalid("stat", "the metric has no such stat")
	}
	return m, nil
}

func invalid(field, message string) *apierr.Error {
	return apierr.NewValidation([]apierr.ValidationIssue{{Path: []any{field}, Message: message}})
}
