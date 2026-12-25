package analytics

import (
	"context"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

const (
	omissionsTag = "Omissions"
	actionsTag   = "Actions"
)

// omissionSummaryInput is the window and the agent of the summary. The bounds stay text: the response echoes them as
// they were sent.
type omissionSummaryInput struct {
	EnvironmentPath
	From  string `query:"from" format:"date-time" doc:"Start of the time window, inclusive; by default 24 hours before to."`
	To    string `query:"to" format:"date-time" doc:"End of the time window, exclusive; by default now."`
	Agent string `query:"agent" minLength:"1" maxLength:"1024" doc:"Only this agent: an id from listEnvironmentAgents."`
}

type omissionsInput struct {
	EnvironmentPath
	RangeQuery
	Agent string `query:"agent" minLength:"1" maxLength:"1024" doc:"Only this agent: an id from listEnvironmentAgents."`
	Kind  string `query:"kind" enum:"no_retrieval,tool_failed,retrieval_failed,stale_context" doc:"Only omissions of this kind."`
	PageQuery
}

type toolStatsInput struct {
	EnvironmentPath
	RangeQuery
	Agent  string `query:"agent" minLength:"1" maxLength:"1024" doc:"Only this agent: an id from listEnvironmentAgents."`
	Offset int    `query:"offset" minimum:"0" maximum:"1000000" default:"0" doc:"Tools to skip: the nextOffset of the previous page."`
}

type (
	omissionSummaryOutput struct{ Body OmissionSummaryBody }
	omissionsOutput       struct{ Body OmissionPageBody }
	toolStatsOutput       struct{ Body ToolStatsPageBody }
)

// rangeQuery is the window of the summary: the bounds sent, the missing ones defaulted, in order.
func (in *omissionSummaryInput) rangeQuery(now time.Time) (RangeQuery, error) {
	var q RangeQuery
	var err error
	if in.From != "" {
		if q.From, err = parseBound("from", in.From); err != nil {
			return q, err
		}
	}
	if in.To != "" {
		if q.To, err = parseBound("to", in.To); err != nil {
			return q, err
		}
	}
	q = defaultRange(q, now)
	return q, q.checkOrder()
}

// boundText is the bound as the caller sent it, else the instant the API filled in.
func boundText(sent string, filled time.Time) string {
	if sent != "" {
		return sent
	}
	return wire.ISO(filled)
}

// parseBound is the instant of a date-time the schema already accepted.
func parseBound(field, text string) (time.Time, error) {
	t, err := time.Parse(time.RFC3339Nano, text)
	if err != nil {
		return time.Time{}, validationAt(field, "expected string to be RFC 3339 date-time")
	}
	return t, nil
}

func registerOmissions(a *api.API, svc *Service) {
	registerRead(a, omissionsTag, "getOmissionSummary", "omissions/summary", "Omissions per kind",
		"Count per kind, filtered by `from` (inclusive), `to` (exclusive) and `agent`. A kind whose signals are missing is `unavailable` with the reason, never 0. Without `from` and `to` the window is the last 24 hours.", true,
		func(ctx context.Context, t guard.Tenant, in *omissionSummaryInput) (*omissionSummaryOutput, error) {
			q, err := in.rangeQuery(svc.now())
			if err != nil {
				return nil, err
			}
			out, err := svc.OmissionSummary(ctx, ctxOf(t), in.EnvironmentID, OmissionQuery{
				From: q.From, To: q.To, FromText: boundText(in.From, q.From), ToText: boundText(in.To, q.To), Agent: in.Agent,
			})
			return &omissionSummaryOutput{Body: omissionSummaryBody(out)}, err
		})
	api.Register(a, readOperation(omissionsTag, "listOmissions", "omissions", "Omissions of an environment",
		"Newest first (keyset on time, turn, kind, subject), filtered by `kind`, `from` (inclusive), `to` (exclusive) and `agent`. "+
			"Kinds whose signals are missing are listed in `unavailable` and give no rows. Without `from` and `to` the window is the last 24 hours.", true).
		Columns("occurredAt", "kind", "subject", "reason", "confidence", "turnRef"),
		guard.Permission(readEnvironment), func(ctx context.Context, t guard.Tenant, in *omissionsInput) (*omissionsOutput, error) {
			if err := svc.orderedRange(&in.RangeQuery, &in.Cursor); err != nil {
				return nil, err
			}
			out, err := svc.ListOmissions(ctx, ctxOf(t), in.EnvironmentID, OmissionQuery{
				From: in.From, To: in.To, Agent: in.Agent, Kind: in.Kind, Limit: in.Limit, Cursor: in.Cursor,
			})
			out.NextCursor = in.nextCursor(out.NextCursor)
			return &omissionsOutput{Body: omissionPageBody(out)}, err
		})
	api.Register(a, readOperation(actionsTag, "listToolStats", "actions/tools", "Calls per tool in a window",
		"Without `from` and `to` the window is the last 24 hours; at most 30 days. Calls with reads, writes and `unknown`, failures, median and p95 duration, "+
			"and the endpoints and tables the operations of the tool reached. `agent` keeps one agent. A later page (`offset` above 0) needs `from` and `to`: pass the `window` of the first page.", true).
		Columns("toolName", "calls", "failures", "reads", "writes", "duration.medianMs", "duration.p95Ms"),
		guard.Permission(readEnvironment), func(ctx context.Context, t guard.Tenant, in *toolStatsInput) (*toolStatsOutput, error) {
			if err := svc.offsetRange(&in.RangeQuery, in.Offset); err != nil {
				return nil, err
			}
			out, err := svc.ToolStats(ctx, ctxOf(t), in.EnvironmentID, ToolStatsQuery{
				From: in.From, To: in.To, Agent: in.Agent, Offset: in.Offset,
			})
			return &toolStatsOutput{Body: toolStatsPageBody(out)}, err
		})
}
