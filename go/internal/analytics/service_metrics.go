package analytics

import (
	"context"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
)

// EnvironmentMetrics is the metrics of the environment, filtered by the arrival of the spans (`from` inclusive,
// `to` exclusive) and by agent, in one snapshot. NOT_FOUND for an agent with no turn span in the window.
func (s *Service) EnvironmentMetrics(ctx context.Context, c tenant.Context, environmentID string, q MetricsQuery) (EnvironmentMetrics, error) {
	return readAgentScoped(ctx, s, c, environmentID, q.agentOf(), q.From, q.To, func(ctx context.Context, tx db.TenantTx, env db.Environment) (EnvironmentMetrics, error) {
		probes, err := loadEnvProbes(ctx, tx, env)
		if err != nil {
			return EnvironmentMetrics{}, err
		}
		metrics, err := environmentMetricsIn(ctx, tx, env, probes, q, nil, nil)
		return EnvironmentMetrics{EnvironmentID: env.EnvironmentID, Query: q, Metrics: metrics}, err
	})
}

// envProbes is what the signal probes of an environment answered in the snapshot of one read.
type envProbes struct {
	present      map[Signal]bool
	hasRetrieval bool
}

// loadEnvProbes reads the signals of the environment and whether it has a retrieval call.
func loadEnvProbes(ctx context.Context, tx db.TenantTx, env db.Environment) (envProbes, error) {
	present, err := loadSignals(ctx, tx, env)
	if err != nil {
		return envProbes{}, err
	}
	hasRetrieval, err := loadAnyRetrieval(ctx, tx, env)
	return envProbes{present, hasRetrieval}, err
}

// environmentMetricsIn is the metrics of the environment inside an open transaction. staleContext is the stale context of the same slice when the
// caller already has it (it is not read again); only is the metrics to compute (all when empty): the sums of retrievals with ids to turns rebuilt are
// read only when one of them is asked for.
func environmentMetricsIn(ctx context.Context, tx db.TenantTx, env db.Environment, probes envProbes, q MetricsQuery, staleContext *StaleContextAggregate, only []string) ([]MetricResult, error) {
	var err error
	var sums map[string]metricSum
	if wantsCountedMetric(only) {
		if sums, err = readMetricSums(ctx, tx, env, q); err != nil {
			return nil, err
		}
	}
	out := make([]MetricResult, 0, len(metricIDs))
	for _, id := range metricIDs {
		if !wantsMetric(only, id) {
			continue
		}
		base, spec := metricBase(id), metricCatalog[id]
		var result MetricResult
		switch w := unavailableWhy(spec.requires, spec.needsRetrieval, probes.present, probes.hasRetrieval); {
		case w != nil:
			result = unavailableMetric(base, *w, nil)
		case id == metricStaleContext:
			result, err = staleContextResult(ctx, tx, env, q, base, staleContext)
		default:
			result, err = countedMetric(base, sums[id])
		}
		if err != nil {
			return nil, err
		}
		out = append(out, result)
	}
	return out, nil
}

// readMetricSums reads the sums of retrievals with ids, tool calls linked and turns rebuilt with nested loops off: an aggregate reads many rows on purpose, and with an
// agent the planner would estimate about one row and rescan the turn CTE per row.
func readMetricSums(ctx context.Context, tx db.TenantTx, env db.Environment, q MetricsQuery) (sums map[string]metricSum, err error) {
	// The JIT stays off for the rest of the transaction: compiling costs more than these statements run.
	if err := tx.SetLocal(ctx, db.JIT(false)); err != nil {
		return nil, err
	}
	err = withoutNestedLoops(ctx, tx, func() (err error) {
		sums, err = loadMetricSums(ctx, tx, env, q.From, q.To, q.agentOf())
		return err
	})
	return sums, err
}

// staleContextResult is the stale context of the slice, from the aggregate the caller gave or read here.
func staleContextResult(ctx context.Context, tx db.TenantTx, env db.Environment, q MetricsQuery, base MetricResult, given *StaleContextAggregate) (MetricResult, error) {
	if given != nil {
		return staleContextMetric(base, *given), nil
	}
	scope := StaleContextScope{From: &q.From, To: &q.To, Agent: q.Agent}
	agg, err := aggregateStaleContext(ctx, tx, env, scope, StaleContextOptions{}, nil)
	if err != nil {
		return MetricResult{}, err
	}
	return staleContextMetric(base, agg), nil
}
