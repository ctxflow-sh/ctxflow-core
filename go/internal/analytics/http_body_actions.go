package analytics

import (
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/slicesx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/trace"
)

// The bodies of the actions responses.

// ToolTargetsPageBody is a page of the destinations of one tool.
type ToolTargetsPageBody struct {
	Window      AppliedWindow    `json:"window"`
	Items       []ToolTargetBody `json:"items"`
	TargetCount int              `json:"targetCount" doc:"All distinct destinations of the tool in the window."`
	NextOffset  *int             `json:"nextOffset" nullable:"true" doc:"offset of the next page; null on the last one."`
}

func toolTargetsPageBody(p ToolTargetsPage) ToolTargetsPageBody {
	return ToolTargetsPageBody{
		Window: p.Window, Items: slicesx.Map(p.Items, func(t ToolTarget) ToolTargetBody { return ToolTargetBody(t) }),
		TargetCount: p.TargetCount, NextOffset: p.NextOffset,
	}
}

// ActionTotalsBody is the calls of a user, or of the unattributed bucket, in the slice.
type ActionTotalsBody struct {
	Calls       int     `json:"calls" doc:"Logical calls (a client/server pair counts once)."`
	Failures    int     `json:"failures" doc:"Calls with status error on either side, among tool calls only (a native retrieval tool is one): a failed generic retrieval, rerank or select step is a retrieval_failed omission, not a failure here."`
	RemoteCalls int     `json:"remoteCalls" doc:"Calls that cross a process boundary: span kind CLIENT, MCP or RPC, or reported by the server side (a server span is by definition not in-process, even without its client twin)."`
	LocalCalls  int     `json:"localCalls" doc:"calls - remoteCalls: in-process calls."`
	LastCallAt  *string `json:"lastCallAt" nullable:"true" format:"date-time" doc:"ISO 8601, event time of the latest turn with a call; null when there are none."`
}

func actionTotalsBody(t ActionTotals) ActionTotalsBody { return ActionTotalsBody(t) }

// UserActionsBody is the calls of one end user.
type UserActionsBody struct {
	Calls       int     `json:"calls" doc:"Logical calls (a client/server pair counts once)."`
	Failures    int     `json:"failures"`
	RemoteCalls int     `json:"remoteCalls"`
	LocalCalls  int     `json:"localCalls"`
	LastCallAt  *string `json:"lastCallAt" nullable:"true" format:"date-time"`
	UserRef     string  `json:"userRef" doc:"The user id as received (user.id); pass it as user to list the calls."`
}

// ToolActionsBody is the calls and failures of one tool in the slice.
type ToolActionsBody struct {
	ToolName string `json:"toolName"`
	Calls    int    `json:"calls"`
	Failures int    `json:"failures"`
}

// ActionsSummaryBody is the whole-slice figures above the per-user list.
type ActionsSummaryBody struct {
	Totals ActionTotalsBody  `json:"totals" doc:"All logical calls of the slice, attributed or not."`
	Users  int               `json:"users" doc:"Distinct end users with at least one call."`
	ByTool []ToolActionsBody `json:"byTool" doc:"The tools with most calls, at most 10, most first."`
}

// ActionUsersPageBody is a page of users by calls, most first.
type ActionUsersPageBody struct {
	Items        []UserActionsBody                `json:"items"`
	NextCursor   *string                          `json:"nextCursor" nullable:"true" minLength:"1"`
	Summary      api.Nullable[ActionsSummaryBody] `json:"summary" doc:"Whole-slice summary (it does not depend on the page). Only the first page (no cursor) has it: pages after it, and an unavailable environment, have null."`
	Unattributed api.Nullable[ActionTotalsBody]   `json:"unattributed" doc:"Calls whose turn names no user; present on every page. Null when unavailable."`
	Unavailable  *string                          `json:"unavailable" nullable:"true" doc:"Why the actions cannot be computed (tool calls not received); then no figure is a 0."`
}

func actionUsersPageBody(p ActionUsersPage) ActionUsersPageBody {
	out := ActionUsersPageBody{Items: make([]UserActionsBody, len(p.Items)), NextCursor: p.NextCursor, Unavailable: p.Unavailable}
	for i, u := range p.Items {
		out.Items[i] = UserActionsBody{
			Calls: u.Calls, Failures: u.Failures, RemoteCalls: u.RemoteCalls, LocalCalls: u.LocalCalls, LastCallAt: u.LastCallAt, UserRef: u.UserRef,
		}
	}
	if p.Summary != nil {
		byTool := slicesx.Map(p.Summary.ByTool, func(t toolCountRow) ToolActionsBody { return ToolActionsBody(t) })
		out.Summary = api.Some(ActionsSummaryBody{Totals: actionTotalsBody(p.Summary.Totals), Users: p.Summary.Users, ByTool: byTool})
	}
	if p.Unattributed != nil {
		out.Unattributed = api.Some(actionTotalsBody(*p.Unattributed))
	}
	return out
}

// ActionCallBody is one logical tool call.
type ActionCallBody struct {
	ID                string         `json:"id" doc:"The hashed span ref (span.span_ref) of the call's head row (the client row of a pair): stable, and the keyset tie-break. It is also the value of ?call= on the turn page."`
	Span              trace.SpanLink `json:"span" doc:"The head row of the call, for the trace explorer."`
	ToolName          string         `json:"toolName"`
	Status            *string        `json:"status" nullable:"true" doc:"error if either side failed, else ok if either succeeded or finished with an unset status, else the status as derived."`
	Remote            bool           `json:"remote" doc:"Same rule as ActionTotals.remoteCalls."`
	Sides             []string       `json:"sides" enum:"client,server" doc:"Sides that reported it, client and/or server."`
	UserRef           *string        `json:"userRef" nullable:"true" doc:"The user id as received; null when the call names none (unattributed)."`
	AgentID           *string        `json:"agentId" nullable:"true" doc:"The agent of the call's turn (AgentRef.id); null when the call is in no turn."`
	ConversationRef   *string        `json:"conversationRef" nullable:"true" doc:"Stable id of the conversation for links; null with no conversation."`
	ConversationKey   *string        `json:"conversationKey" nullable:"true" doc:"The conversation id as emitted by the instrumentation; null with no conversation."`
	ConversationTitle *string        `json:"conversationTitle" nullable:"true" doc:"Title the instrumentation declared for the conversation; null when it declared none."`
	TurnRef           *string        `json:"turnRef" nullable:"true" doc:"Stable id of the turn for links; null when the call is in no turn."`
	OccurredAt        string         `json:"occurredAt" format:"date-time" doc:"ISO 8601, start of the call."`
	Access            *string        `json:"access" nullable:"true" enum:"read,write,unknown" doc:"What the call did, observed: write if any operation inside it wrote."`
	DurationMs        *int64         `json:"durationMs" nullable:"true" doc:"Milliseconds from the first start to the last end of the call's sides; null when no span reported them."`
}

// ActionCallPageBody is a page of calls, newest first.
type ActionCallPageBody struct {
	Items       []ActionCallBody `json:"items"`
	NextCursor  *string          `json:"nextCursor" nullable:"true" minLength:"1"`
	Unavailable *string          `json:"unavailable" nullable:"true"`
}

func actionCallPageBody(p ActionCallPage) ActionCallPageBody {
	out := ActionCallPageBody{Items: make([]ActionCallBody, len(p.Items)), NextCursor: p.NextCursor, Unavailable: p.Unavailable}
	for i, c := range p.Items {
		out.Items[i] = ActionCallBody{
			ID: c.ID, Span: trace.SpanLink{TraceRef: c.TraceRef, SpanRef: c.ID, LedgerSeq: &c.LedgerSeq}, ToolName: c.ToolName, Status: c.Status, Remote: c.Remote,
			Sides: c.Sides, UserRef: c.UserRef, AgentID: c.AgentID, ConversationRef: c.ConversationRef, ConversationKey: c.ConversationKey,
			ConversationTitle: c.ConversationTitle, TurnRef: c.TurnRef, OccurredAt: c.OccurredAt, Access: c.Access, DurationMs: c.DurationMs,
		}
	}
	return out
}
