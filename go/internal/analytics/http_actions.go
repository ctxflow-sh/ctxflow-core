package analytics

import (
	"context"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
)

type toolTargetsInput struct {
	EnvironmentPath
	RangeQuery
	Agent    string `query:"agent" minLength:"1" maxLength:"1024" doc:"Only this agent: an id from listEnvironmentAgents."`
	ToolName string `query:"toolName" required:"true" minLength:"1" maxLength:"4096" doc:"The tool name as stored (unknown for the unnamed tool)."`
	Offset   int    `query:"offset" minimum:"0" maximum:"1000000" default:"0" doc:"Destinations to skip: the nextOffset of the previous page."`
	Limit    int    `query:"limit" minimum:"1" maximum:"100" default:"50" doc:"Destinations per page."`
}

type actionUsersInput struct {
	EnvironmentPath
	RangeQuery
	Agent string `query:"agent" minLength:"1" maxLength:"1024" doc:"Only this agent: an id from listEnvironmentAgents."`
	PageQuery
}

type actionCallsInput struct {
	EnvironmentPath
	RangeQuery
	Agent        string `query:"agent" minLength:"1" maxLength:"1024" doc:"Only this agent: an id from listEnvironmentAgents."`
	User         string `query:"user" minLength:"1" maxLength:"256" doc:"Only calls of this end user, by user.id."`
	Unattributed bool   `query:"unattributed" doc:"Only the calls with no user; not with user. Accepts true or false."`
	PageQuery
}

type (
	toolTargetsOutput struct{ Body ToolTargetsPageBody }
	actionUsersOutput struct{ Body ActionUsersPageBody }
	actionCallsOutput struct{ Body ActionCallPageBody }
)

// registerActions declares listActionCalls, listToolTargets and listActionUsers. listToolStats is with the omissions.
func registerActions(a *api.API, svc *Service) {
	api.Register(a, readOperation(actionsTag, "listActionCalls", "actions/calls", "Tool calls of an environment",
		"Newest first (keyset on event time, call id), with status, remote/local, conversation and turn. `user` keeps one user, "+
			"`unattributed=true` the calls with no user; plus `from`, `to` and `agent` as the other reads. Without `from` and `to` the window is the last 24 hours.", true).
		Columns("id", "toolName", "occurredAt", "status", "durationMs", "access", "userRef", "turnRef"),
		guard.Permission(readEnvironment), func(ctx context.Context, t guard.Tenant, in *actionCallsInput) (*actionCallsOutput, error) {
			if err := svc.orderedRange(&in.RangeQuery, &in.Cursor); err != nil {
				return nil, err
			}
			if in.User != "" && in.Unattributed {
				return nil, validationAt("user", "`user` and `unattributed` are exclusive")
			}
			out, err := svc.ActionCalls(ctx, ctxOf(t), in.EnvironmentID, ActionsQuery{
				From: in.From, To: in.To, Agent: in.Agent, User: in.User, Unattributed: in.Unattributed, Limit: in.Limit, Cursor: in.Cursor,
			})
			out.NextCursor = in.nextCursor(out.NextCursor)
			return &actionCallsOutput{Body: actionCallPageBody(out)}, err
		})
	registerRead(a, actionsTag, "listToolTargets", "actions/tools/targets", "Destinations of one tool in a window",
		"Endpoints, tables and MCP resources, most calls first, a page at a time from `offset`. Without `from` and `to` the window is the last 24 hours; at most 30 days. "+
			"The per-tool view embeds the first ones; this reads the rest. A later page (`offset` above 0) needs `from` and `to`: pass the `window` of the first page.", false,
		func(ctx context.Context, t guard.Tenant, in *toolTargetsInput) (*toolTargetsOutput, error) {
			if err := svc.offsetRange(&in.RangeQuery, in.Offset); err != nil {
				return nil, err
			}
			out, err := svc.ToolTargets(ctx, ctxOf(t), in.EnvironmentID, ToolTargetsQuery{
				From: in.From, To: in.To, Agent: in.Agent, ToolName: in.ToolName, Offset: in.Offset, Limit: in.Limit,
			})
			return &toolTargetsOutput{Body: toolTargetsPageBody(out)}, err
		})
	registerRead(a, actionsTag, "listActionUsers", "actions/users", "Tool calls per end user",
		"Calls, failures and remote/local per user (identity `user.id`), most calls first (keyset), plus the explicit unattributed bucket. "+
			"Filtered by `from` (inclusive), `to` (exclusive) and `agent`. The user is not verified. Without `from` and `to` the window is the last 24 hours.", false,
		func(ctx context.Context, t guard.Tenant, in *actionUsersInput) (*actionUsersOutput, error) {
			if err := svc.orderedRange(&in.RangeQuery, &in.Cursor); err != nil {
				return nil, err
			}
			out, err := svc.ActionUsers(ctx, ctxOf(t), in.EnvironmentID, ActionsQuery{
				From: in.From, To: in.To, Agent: in.Agent, Limit: in.Limit, Cursor: in.Cursor,
			})
			out.NextCursor = in.nextCursor(out.NextCursor)
			return &actionUsersOutput{Body: actionUsersPageBody(out)}, err
		})
}
