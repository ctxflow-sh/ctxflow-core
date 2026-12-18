package analytics

import (
	"context"
	"net/http"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
)

type metricsInput struct {
	EnvironmentPath
	RangeQuery
	Agent string `query:"agent" minLength:"1" maxLength:"1024"`
}

type metricsOutput struct{ Body EnvironmentMetricsBody }

// registerMetrics declares getEnvironmentMetrics.
func registerMetrics(a *api.API, svc *Service) {
	api.Register(a, api.Operation{
		ID: "getEnvironmentMetrics", Method: http.MethodGet, Path: "/environments/{environmentId}/metrics",
		Tags: []string{"Environments"}, Summary: "Metrics M3, M4, M5 and C6 of an environment",
		Description: "Each as numerator and denominator, filtered by `from` (inclusive), `to` (exclusive) and `agent`. " +
			"A metric whose signals are missing is `unavailable` with the reason.",
		Audience: api.AudiencePublic, Status: api.StatusDone, Scope: api.ScopeProject, MCP: &api.MCP{Expose: true},
		Errors: []apierr.Code{apierr.Validation, apierr.NotFound},
	}, guard.Permission(readEnvironment), func(ctx context.Context, t guard.Tenant, in *metricsInput) (*metricsOutput, error) {
		if err := in.checkOrder(); err != nil {
			return nil, err
		}
		out, err := svc.EnvironmentMetrics(ctx, ctxOf(t), in.EnvironmentID, MetricsQuery{Range: in.window(), Agent: nonEmpty(in.Agent)})
		return &metricsOutput{Body: environmentMetricsBody(out)}, err
	})
}
