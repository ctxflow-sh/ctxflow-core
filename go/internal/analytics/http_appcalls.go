package analytics

import (
	"context"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
)

type appCallsInput struct {
	EnvironmentPath
	RangeQuery
	Offset int `query:"offset" minimum:"0" maximum:"1000000" default:"0" doc:"Groups to skip: the nextOffset of the previous page."`
}

type appCallRowsInput struct {
	EnvironmentPath
	RangeQuery
	PageQuery
	Protocol       string               `query:"protocol" required:"true" enum:"http,db,mcp" doc:"The protocol of the group, from listAppCallGroups."`
	ServiceName    api.Optional[string] `query:"serviceName" maxLength:"4096" doc:"The serviceName of the group; omit it when the group has none."`
	Host           api.Optional[string] `query:"host" maxLength:"4096" doc:"The host of the group; omit it when the group has none."`
	TargetTemplate api.Optional[string] `query:"targetTemplate" maxLength:"4096" doc:"The targetTemplate of the group; omit it when the group has none."`
	Transport      api.Optional[string] `query:"transport" enum:"model,mcp" doc:"Any value gives an empty page: a transport call has no row of its own."`
}

type (
	appCallsOutput    struct{ Body AppCallsPage }
	appCallRowsOutput struct{ Body AppCallRowsPage }
)

func optionalText(o api.Optional[string]) *string {
	if !o.IsSet {
		return nil
	}
	return &o.Value
}

func (in *appCallRowsInput) key() appCallGroupKey {
	return appCallGroupKey{
		Protocol: in.Protocol, Service: optionalText(in.ServiceName), Host: optionalText(in.Host),
		Template: optionalText(in.TargetTemplate),
	}
}

func registerAppCalls(a *api.API, svc *Service) {
	api.Register(a, readOperation(dataTag, "listAppCallGroups", "data/app-calls", "App calls grouped by service, protocol, host and route",
		"The HTTP, database and MCP calls of traces with no turn, grouped by service, protocol, host and route template with counts, "+
			"median and p95. Without `from` and `to` the window is the last 24 hours; at most 30 days apart. Never content: no query, SQL, arguments or results. A later page (`offset` above 0) needs `from` and `to`: pass the `window` of the first page.", true).
		Columns("serviceName", "protocol", "host", "targetTemplate", "calls", "errors", "medianMs", "p95Ms"),
		guard.Permission(readEnvironment), func(ctx context.Context, t guard.Tenant, in *appCallsInput) (*appCallsOutput, error) {
			if err := svc.offsetRange(&in.RangeQuery, in.Offset); err != nil {
				return nil, err
			}
			out, err := svc.AppCalls(ctx, ctxOf(t), in.EnvironmentID, in.window(), in.Offset)
			return &appCallsOutput{Body: out}, err
		})
	api.Register(a, readOperation(dataTag, "listAppCalls", "data/app-calls/calls", "The calls of one app-call group",
		"The group is named by service, protocol, host and template (an absent key is null), newest first, paginated with a cursor. "+
			"Without `from` and `to` the window is the last 24 hours.", false).
		Columns("id", "startedAt", "serviceName", "method", "host", "targetTemplate", "status", "durationMs"),
		guard.Permission(readEnvironment), func(ctx context.Context, t guard.Tenant, in *appCallRowsInput) (*appCallRowsOutput, error) {
			if err := svc.cappedRange(&in.RangeQuery, &in.Cursor); err != nil {
				return nil, err
			}
			out, err := svc.AppCallRows(ctx, ctxOf(t), in.EnvironmentID, in.window(), in.key(), in.Transport.IsSet, in.page())
			out.NextCursor = in.nextCursor(out.NextCursor)
			return &appCallRowsOutput{Body: out}, err
		})
}
