package analytics

import (
	"context"
	"net/http"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
)

type healthInput struct {
	EnvironmentPath
	RangeQuery
}

type healthOutput struct{ Body HealthBody }

type agentsOutput struct{ Body []AgentRef }

// registerHealth declares getEnvironmentHealth and listEnvironmentAgents.
func registerHealth(a *api.API, svc *Service) {
	api.Register(a, api.Operation{
		ID: "getEnvironmentHealth", Method: http.MethodGet, Path: "/environments/{environmentId}/health", Tags: []string{"Environments"},
		Summary: "Health of an environment",
		Description: "Its landing view: the four tiles (stale context, missing retrieval, never retrieved, failed tools), the secondary figures, at most 5 " +
			"\"Needs attention\" rows and the figures that are not measured, and the data side (what was received, the pipeline runs, the artifacts, the " +
			"freshness of the context), over `from` (inclusive) and `to` (exclusive). One snapshot.",
		Audience: api.AudiencePublic, Status: api.StatusDone, Scope: api.ScopeProject,
		MCP:    &api.MCP{Expose: true, Description: "Good first read of an environment: its landing view, with what needs attention."},
		Errors: []apierr.Code{apierr.Validation, apierr.NotFound},
	}, guard.Permission(readEnvironment), func(ctx context.Context, t guard.Tenant, in *healthInput) (*healthOutput, error) {
		if err := in.checkOrder(); err != nil {
			return nil, err
		}
		out, err := svc.Health(ctx, tenant.From(t), in.EnvironmentID, in.window())
		return &healthOutput{Body: healthBody(out)}, err
	})
	api.Register(a, api.Operation{
		ID: "listEnvironmentAgents", Method: http.MethodGet, Path: "/environments/{environmentId}/agents", Tags: []string{"Environments"},
		Summary: "Agents seen in a window",
		Description: "The options of the `agent` filter, by name: the distinct agent id (`agent_name`, else `agent_key`) of the turn spans received in " +
			"`[from, to)`. An agent span with an agent or a tool span above it, before any step span, is a sub-agent, not a turn.",
		Audience: api.AudiencePublic, Status: api.StatusDone, Scope: api.ScopeProject, MCP: &api.MCP{Expose: true},
		Errors: []apierr.Code{apierr.Validation, apierr.NotFound},
	}, guard.Permission(readEnvironment), func(ctx context.Context, t guard.Tenant, in *healthInput) (*agentsOutput, error) {
		if err := in.checkOrder(); err != nil {
			return nil, err
		}
		out, err := svc.Agents(ctx, tenant.From(t), in.EnvironmentID, in.window())
		if out == nil {
			out = []AgentRef{}
		}
		return &agentsOutput{Body: out}, err
	})
}
