package analytics

import (
	"context"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
)

// EnvironmentMetrics is M3, M4, M5 and C6 of the environment, filtered by the arrival of the spans (`from` inclusive,
// `to` exclusive) and by agent, in one snapshot. NOT_FOUND for an agent with no turn span in the window.
func (s *Service) EnvironmentMetrics(ctx context.Context, c tenant.Context, environmentID string, q MetricsQuery) (out EnvironmentMetrics, err error) {
	err = s.read(ctx, c, environmentID, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		if err := s.requireAgent(ctx, tx, env, q.Agent, q.From, q.To); err != nil {
			return err
		}
		out, err = environmentMetricsIn(ctx, tx, env, q, nil, nil)
		return err
	})
	return out, err
}

// environmentMetricsIn is the metrics of the environment inside an open transaction. c6 is C6 of the same slice when the
// caller already has it (it is not read again); only is the metrics to compute (all when empty): the sums of M3 to M5 are
// read only when one of them is asked for.
func environmentMetricsIn(ctx context.Context, tx db.TenantTx, env db.Environment, q MetricsQuery, c6 *C6Aggregate, only []string) (EnvironmentMetrics, error) {
	present, err := loadSignals(ctx, tx, env)
	if err != nil {
		return EnvironmentMetrics{}, err
	}
	hasRetrieval, err := loadAnyRetrieval(ctx, tx, env)
	if err != nil {
		return EnvironmentMetrics{}, err
	}
	var sums map[string]metricSum
	if wantsCountedMetric(only) {
		if sums, err = readMetricSums(ctx, tx, env, q); err != nil {
			return EnvironmentMetrics{}, err
		}
	}
	out := EnvironmentMetrics{EnvironmentID: env.EnvironmentID, Query: q, Metrics: make([]MetricResult, 0, len(metricIDs))}
	for _, id := range metricIDs {
		if !wantsMetric(only, id) {
			continue
		}
		base, spec := metricBase(id), metricCatalog[id]
		var result MetricResult
		switch w := unavailableWhy(spec.requires, spec.needsRetrieval, present, hasRetrieval); {
		case w != nil:
			result = unavailableMetric(base, *w, nil)
		case id == "C6":
			result, err = c6Result(ctx, tx, env, q, base, c6)
		default:
			result, err = countedMetric(base, sums[id])
		}
		if err != nil {
			return EnvironmentMetrics{}, err
		}
		out.Metrics = append(out.Metrics, result)
	}
	return out, nil
}

// readMetricSums reads the sums of M3, M4 and M5 with nested loops off: an aggregate reads many rows on purpose, and with an
// agent the planner would estimate about one row and rescan the turn CTE per row.
func readMetricSums(ctx context.Context, tx db.TenantTx, env db.Environment, q MetricsQuery) (map[string]metricSum, error) {
	// The JIT stays off for the rest of the transaction: compiling costs more than these statements run.
	if err := tx.SetLocal(ctx, db.NestedLoops(false), db.JIT(false)); err != nil {
		return nil, err
	}
	sums, err := loadMetricSums(ctx, tx, env, q.From, q.To, q.Agent)
	if err != nil {
		return nil, err
	}
	return sums, tx.SetLocal(ctx, db.NestedLoops(false).Reset())
}

// c6Result is C6 of the slice, from the aggregate the caller gave or read here.
func c6Result(ctx context.Context, tx db.TenantTx, env db.Environment, q MetricsQuery, base MetricResult, given *C6Aggregate) (MetricResult, error) {
	if given != nil {
		return c6Metric(base, *given), nil
	}
	scope := C6Scope{From: &q.From, To: &q.To}
	if q.Agent != "" {
		scope.Agent = &q.Agent
	}
	agg, err := c6Aggregate(ctx, tx, env, scope, C6Options{})
	if err != nil {
		return MetricResult{}, err
	}
	return c6Metric(base, agg), nil
}
