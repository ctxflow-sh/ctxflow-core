package analytics

import (
	"context"
	"net/http"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
)

const (
	omissionsTag = "Omissions"
	actionsTag   = "Actions"
)

// omissionSummaryInput is the window and the agent of the summary. The bounds stay text: the response echoes them as
// they were sent.
type omissionSummaryInput struct {
	EnvironmentPath
	From  string `query:"from" required:"true" format:"date-time"`
	To    string `query:"to" required:"true" format:"date-time"`
	Agent string `query:"agent" minLength:"1" maxLength:"1024"`
}

type omissionsInput struct {
	EnvironmentPath
	RangeQuery
	Agent string `query:"agent" minLength:"1" maxLength:"1024"`
	Kind  string `query:"kind" enum:"no_retrieval,tool_failed,retrieval_failed,stale_context"`
	PageQuery
}

type toolStatsInput struct {
	EnvironmentPath
	RangeQuery
	Agent  string `query:"agent" minLength:"1" maxLength:"1024"`
	Offset int    `query:"offset" minimum:"0" maximum:"1000000" default:"0"`
}

type omissionSummaryOutput struct{ Body OmissionSummaryBody }
type omissionsOutput struct{ Body OmissionPageBody }
type toolStatsOutput struct{ Body ToolStatsPageBody }

// parseBound is the instant of a date-time the schema already accepted.
func parseBound(field, text string) (time.Time, error) {
	t, err := time.Parse(time.RFC3339Nano, text)
	if err != nil {
		return time.Time{}, validationAt(field, "Invalid ISO datetime")
	}
	return t, nil
}

// registerTagged declares a read of an environment like registerRead, under a tag of its own.
func registerTagged[I, O any](a *api.API, tag, id, path, summary, description string, mcp bool, h func(context.Context, guard.Tenant, *I) (*O, error)) {
	api.Register(a, api.Operation{
		ID: id, Method: http.MethodGet, Path: "/environments/{environmentId}/" + path, Tags: []string{tag},
		Summary: summary, Description: description,
		Audience: api.AudiencePublic, Status: api.StatusDone, Scope: api.ScopeProject, MCP: &api.MCP{Expose: mcp},
		Errors: []apierr.Code{apierr.Validation, apierr.NotFound},
	}, guard.Permission(readEnvironment), h)
}

// registerOmissions declares getOmissionSummary, listOmissions and listToolStats.
func registerOmissions(a *api.API, svc *Service) {
	registerTagged(a, omissionsTag, "getOmissionSummary", "omissions/summary", "Omissions per kind",
		"Count per kind, filtered by `from` (inclusive), `to` (exclusive) and `agent`. A kind whose signals are missing is `unavailable` with the reason, never 0.", true,
		func(ctx context.Context, t guard.Tenant, in *omissionSummaryInput) (*omissionSummaryOutput, error) {
			from, err := parseBound("from", in.From)
			if err != nil {
				return nil, err
			}
			to, err := parseBound("to", in.To)
			if err != nil {
				return nil, err
			}
			if err := (RangeQuery{From: from, To: to}).checkOrder(); err != nil {
				return nil, err
			}
			out, err := svc.OmissionSummary(ctx, ctxOf(t), in.EnvironmentID, OmissionQuery{
				From: from, To: to, FromText: in.From, ToText: in.To, Agent: in.Agent,
			})
			return &omissionSummaryOutput{Body: omissionSummaryBody(out)}, err
		})
	registerTagged(a, omissionsTag, "listOmissions", "omissions", "Omissions of an environment",
		"Newest first (keyset on time, turn, kind, subject), filtered by `kind`, `from` (inclusive), `to` (exclusive) and `agent`. "+
			"Kinds whose signals are missing are listed in `unavailable` and give no rows.", true,
		func(ctx context.Context, t guard.Tenant, in *omissionsInput) (*omissionsOutput, error) {
			if err := in.checkOrder(); err != nil {
				return nil, err
			}
			out, err := svc.ListOmissions(ctx, ctxOf(t), in.EnvironmentID, OmissionQuery{
				From: in.From, To: in.To, Agent: in.Agent, Kind: in.Kind, Limit: in.Limit, Cursor: in.Cursor,
			})
			return &omissionsOutput{Body: omissionPageBody(out)}, err
		})
	registerTagged(a, actionsTag, "listToolStats", "actions/tools", "Calls per tool in a window",
		"`from` and `to` are required (at most 30 days): calls with reads, writes and `unknown`, failures, median and p95 duration, "+
			"and the endpoints and tables the operations of the tool reached. `agent` keeps one agent.", true,
		func(ctx context.Context, t guard.Tenant, in *toolStatsInput) (*toolStatsOutput, error) {
			if err := in.checkWindow(); err != nil {
				return nil, err
			}
			out, err := svc.ToolStats(ctx, ctxOf(t), in.EnvironmentID, ToolStatsQuery{
				From: in.From, To: in.To, Agent: in.Agent, Offset: in.Offset,
			})
			return &toolStatsOutput{Body: toolStatsPageBody(out)}, err
		})
}
