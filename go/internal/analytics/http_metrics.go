package analytics

import (
	"context"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
)

type metricsInput struct {
	EnvironmentPath
	RangeQuery
	Agent string `query:"agent" minLength:"1" maxLength:"1024" doc:"Only this agent: an id from listEnvironmentAgents."`
}

type metricsOutput struct{ Body EnvironmentMetricsBody }

type loadInput struct {
	EnvironmentPath
	RangeQuery
}

type loadOutput[B any] struct{ Body B }

// loadHandler answers a read of the load of an environment over the window of the request.
func loadHandler[T, B any](svc *Service, read func(context.Context, tenant.Context, string, Range) (T, error), body func(Range, T) B) func(context.Context, guard.Tenant, *loadInput) (*loadOutput[B], error) {
	return func(ctx context.Context, t guard.Tenant, in *loadInput) (*loadOutput[B], error) {
		if err := svc.orderedRange(&in.RangeQuery, nil); err != nil {
			return nil, err
		}
		out, err := read(ctx, ctxOf(t), in.EnvironmentID, in.window())
		return &loadOutput[B]{Body: body(in.window(), out)}, err
	}
}

func registerMetrics(a *api.API, svc *Service) {
	registerRead(a, environmentsTag, "getEnvironmentMetrics", "metrics", "Metrics of an environment",
		"Each as numerator and denominator, filtered by `from` (inclusive), `to` (exclusive) and `agent`. "+
			"A metric whose signals are missing is `unavailable` with the reason. Without `from` and `to` the window is the last 24 hours.", true, func(ctx context.Context, t guard.Tenant, in *metricsInput) (*metricsOutput, error) {
			if err := svc.orderedRange(&in.RangeQuery, nil); err != nil {
				return nil, err
			}
			out, err := svc.EnvironmentMetrics(ctx, ctxOf(t), in.EnvironmentID, MetricsQuery{Range: in.window(), Agent: nonEmpty(in.Agent)})
			return &metricsOutput{Body: environmentMetricsBody(out)}, err
		})
	registerRead(a, environmentsTag, "getTurnMetrics", "metrics/turns", "Turns of an environment",
		"The turns and their latency per UTC day of their start and over the whole range. The range selects by the time received, from "+
			"`from` (inclusive) to `to` (exclusive); a turn that started on a UTC day outside it counts in the total (`startedOutside`) and on no day. "+
			"The turns are the ones the health of the environment counts over the same range. Without `from` and `to` the window is the last 24 hours.", false,
		loadHandler(svc, svc.TurnMetrics, turnMetricsBody))
	registerRead(a, environmentsTag, "getModelCallMetrics", "metrics/model-calls", "Model calls of an environment",
		"The model calls, their latency and their tokens per UTC day of their start, per provider and model and over the whole range. The range "+
			"selects by the time received, from `from` (inclusive) to `to` (exclusive); a call that started on a UTC day outside it counts in the total "+
			"(`startedOutside`) and in its model, on no day. A call that wraps another call that reports tokens is counted once: as its direct parent, or through plain spans when it was still open as the inner one started. Without `from` and `to` the window is the last 24 hours.", false,
		loadHandler(svc, svc.ModelCallMetrics, modelCallMetricsBody))
}
