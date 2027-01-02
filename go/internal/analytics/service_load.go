package analytics

import (
	"context"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
)

// TurnMetrics is the turns of the environment over r, per UTC day of their start and in total, in one snapshot. The
// turns are the ones Health counts over the same range.
func (s *Service) TurnMetrics(ctx context.Context, c tenant.Context, environmentID string, r Range) (out TurnLoad, err error) {
	err = s.read(ctx, c, environmentID, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		first, end := rangeDays(r.From, r.To)
		readings, err := loadTurnReadings(ctx, tx, env, turnsRead{from: r.From, to: r.To, bucketFrom: first, bucketTo: end, wholeRange: true})
		out = turnLoadOf(readings)
		return err
	})
	return out, err
}

// ModelCallMetrics is the model calls of the environment over r, per day, per provider and model and in total, in one
// snapshot. With groupBy (groupByAgent or "service", else empty) also per group.
func (s *Service) ModelCallMetrics(ctx context.Context, c tenant.Context, environmentID string, r Range, groupBy string) (CallLoad, error) {
	load := func(ctx context.Context, tx db.TenantTx, env db.Environment, from, to time.Time) ([]callReading, error) {
		return loadCallReadings(ctx, tx, env, from, to, groupBy, 0)
	}
	return readLoad(ctx, s, c, environmentID, r, load, func(readings []callReading) CallLoad {
		out := callLoadOf(readings)
		if groupBy != "" {
			out.Groups = new(callSlicesOf(readings))
		}
		return out
	})
}

// readLoad reads the calls of the environment over r with load, in one snapshot, and arranges them.
func readLoad[R, T any](ctx context.Context, s *Service, c tenant.Context, environmentID string, r Range,
	load func(context.Context, db.TenantTx, db.Environment, time.Time, time.Time) (R, error), arrange func(R) T,
) (out T, err error) {
	err = s.read(ctx, c, environmentID, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		readings, err := load(ctx, tx, env, r.From, r.To)
		out = arrange(readings)
		return err
	})
	return out, err
}

// readWithSignals is read, with the signals the environment has.
func (s *Service) readWithSignals(ctx context.Context, c tenant.Context, environmentID string,
	fn func(ctx context.Context, tx db.TenantTx, env db.Environment, present map[Signal]bool) error,
) error {
	return s.read(ctx, c, environmentID, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		present, err := loadSignals(ctx, tx, env)
		if err != nil {
			return err
		}
		return fn(ctx, tx, env, present)
	})
}

// ToolCallMetrics is the tool calls of the environment over r, per day, per tool and in total, in one snapshot. The
// calls are the ones the failed tools of Health are counted over.
func (s *Service) ToolCallMetrics(ctx context.Context, c tenant.Context, environmentID string, r Range) (out ToolCallLoad, err error) {
	err = s.readWithSignals(ctx, c, environmentID, func(ctx context.Context, tx db.TenantTx, env db.Environment, present map[Signal]bool) error {
		why := windowWhysOf(present, false).failedTools
		var tools []callGroupReading
		var units []unitReading
		if why == nil {
			var err error
			units, err = loadUnitReadings(ctx, tx, env, r.From, r.To, 0)
			if err != nil {
				return err
			}
			for _, u := range units {
				if u.unit == unitTool {
					tools = append(tools, u.callGroupReading)
				}
			}
		}
		out = toolCallLoadOf(why, tools)
		out.Failed = unitFigure(why, units, unitTool, noteNoToolCalls).Total
		return nil
	})
	return out, err
}

// AppCallMetrics is the HTTP, database and MCP calls of the environment over r, per day, per protocol and in total, in
// one snapshot.
func (s *Service) AppCallMetrics(ctx context.Context, c tenant.Context, environmentID string, r Range) (AppCallLoad, error) {
	return readLoad(ctx, s, c, environmentID, r, loadAppCallReadings, appCallLoadOf)
}

// StaleContextMetrics is the retrieved items with a stale source of the environment over r, per day and in total, in
// one snapshot, with the total of the stale context metric.
func (s *Service) StaleContextMetrics(ctx context.Context, c tenant.Context, environmentID string, r Range) (out StaleContextFigure, err error) {
	err = s.readWithSignals(ctx, c, environmentID, func(ctx context.Context, tx db.TenantTx, env db.Environment, present map[Signal]bool) (err error) {
		// Large aggregates and probes: none gains from JIT compiling it.
		if err := tx.SetLocal(ctx, db.JIT(false)); err != nil {
			return err
		}
		out, err = readStaleContextLoad(ctx, tx, env, r, present)
		return err
	})
	return out, err
}

// ContextMetrics is the missing retrieval and the failed tool and retrieval calls of the environment over r, per day
// and in total, in one snapshot, with the totals of Health.
func (s *Service) ContextMetrics(ctx context.Context, c tenant.Context, environmentID string, r Range) (out ContextLoad, err error) {
	err = s.readWithSignals(ctx, c, environmentID, func(ctx context.Context, tx db.TenantTx, env db.Environment, present map[Signal]bool) error {
		hasRetrieval, err := loadAnyRetrieval(ctx, tx, env)
		if err != nil {
			return err
		}
		units, err := loadUnitReadings(ctx, tx, env, r.From, r.To, 0)
		if err != nil {
			return err
		}
		whys := windowWhysOf(present, hasRetrieval)
		out.MissingRetrieval = unitFigure(whys.noRetrieval, units, unitTurn, noteNoTurnsInRange)
		out.FailedTools = unitFigure(whys.failedTools, units, unitTool, noteNoToolCalls)
		out.FailedRetrievals = unitFigure(whys.failedRetrievals, units, unitRetrieval, noteNoRetrievalCalls)
		return nil
	})
	return out, err
}

// readStaleContextLoad is the stale context of the range: the stale context metric and the items per day behind it.
func readStaleContextLoad(ctx context.Context, tx db.TenantTx, env db.Environment, r Range, present map[Signal]bool) (StaleContextFigure, error) {
	var agg *StaleContextAggregate
	if unavailableWithout(metricCatalog[metricStaleContext].requires, present) == nil {
		read, err := aggregateStaleContext(ctx, tx, env, StaleContextScope{From: &r.From, To: &r.To}, StaleContextOptions{ItemDays: true}, nil)
		if err != nil {
			return StaleContextFigure{}, err
		}
		agg = &read
	}
	hasRetrieval, err := loadAnyRetrieval(ctx, tx, env)
	if err != nil {
		return StaleContextFigure{}, err
	}
	metrics, err := environmentMetricsIn(ctx, tx, env, envProbes{present, hasRetrieval}, MetricsQuery{Range: r}, agg, []string{metricStaleContext})
	if err != nil {
		return StaleContextFigure{}, err
	}
	first, end := rangeDays(r.From, r.To)
	return staleContextLoadOf(metricFigure(metrics, metricStaleContext), agg, first.Format(time.DateOnly), bucketLast(end).Format(time.DateOnly)), nil
}
