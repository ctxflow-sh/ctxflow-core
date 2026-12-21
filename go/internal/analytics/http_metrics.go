package analytics

import (
	"context"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
)

type metricsInput struct {
	EnvironmentPath
	RangeQuery
	Agent string `query:"agent" minLength:"1" maxLength:"1024"`
}

type metricsOutput struct{ Body EnvironmentMetricsBody }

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
}
