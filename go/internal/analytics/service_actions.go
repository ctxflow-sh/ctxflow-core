package analytics

import (
	"context"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/trace"
)

// ToolTargetsQuery is the window, the agent, the tool and the page of the destinations of one tool.
type ToolTargetsQuery struct {
	From, To time.Time
	Agent    string
	ToolName string
	Offset   int
	Limit    int
}

// ToolTargets is the destinations of one tool beyond the first ones the per-tool view embeds: a page of lines from the
// offset, most calls first, in the same window and agent.
func (s *Service) ToolTargets(ctx context.Context, c tenant.Context, environmentID string, q ToolTargetsQuery) (out ToolTargetsPage, err error) {
	err = s.read(ctx, c, environmentID, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		if err := s.requireAgent(ctx, tx, env, q.Agent, q.From, q.To); err != nil {
			return err
		}
		w := toolTargetsWindow{From: env.RaiseToFloor(q.From), To: q.To, Agent: nonEmpty(q.Agent)}
		var rows []targetRow
		err := withoutNestedLoops(ctx, tx, func() (err error) {
			rows, err = loadToolTargets(ctx, tx, env, w, q.ToolName, q.Offset, q.Limit)
			return err
		})
		if err != nil {
			return err
		}
		out = toolTargetsPageOf(AppliedWindow{From: wire.ISO(q.From), To: wire.ISO(q.To)}, q.Offset, q.Limit, rows)
		return nil
	})
	return out, err
}

// ActionsQuery is the window and the agent of the per-user views, and the page of the list.
type ActionsQuery struct {
	From, To     time.Time
	Agent        string
	User         string
	Unattributed bool
	Limit        int
	Cursor       string
}

// ActionUsers is the end users of the tool calls of a slice with their calls and failures, most calls first (keyset on
// calls, then user), and the unattributed bucket. The cursor carries the latest arrival of the first page: later pages
// ignore spans that arrived after it, so the order holds. The summary of the slice is only on the first page.
func (s *Service) ActionUsers(ctx context.Context, c tenant.Context, environmentID string, q ActionsQuery) (out ActionUsersPage, err error) {
	err = s.read(ctx, c, environmentID, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		if err := s.requireAgent(ctx, tx, env, q.Agent, q.From, q.To); err != nil {
			return err
		}
		out, err = readActionUsers(ctx, tx, env, q)
		return err
	})
	return out, err
}

func readActionUsers(ctx context.Context, tx db.TenantTx, env db.Environment, q ActionsQuery) (ActionUsersPage, error) {
	present, err := loadSignals(ctx, tx, env)
	if err != nil {
		return ActionUsersPage{}, err
	}
	if reason := actionsUnavailable(present, true); reason != nil {
		return ActionUsersPage{Items: []UserActions{}, Unavailable: reason}, nil
	}
	var after *usersCursor
	if q.Cursor != "" {
		cur, ok := parseUsersCursor(q.Cursor)
		if !ok {
			return ActionUsersPage{}, invalidCursor()
		}
		after = &cur
	}
	var asOf int64
	if after != nil {
		asOf = after.AsOf
	} else if asOf, err = loadArrivalHead(ctx, tx, env); err != nil {
		return ActionUsersPage{}, err
	}
	w := omissionWindow{From: env.RaiseToFloor(q.From), To: q.To, Agent: nonEmpty(q.Agent)}
	var (
		rows         []userTotalsRow
		unattributed totalsRow
		all          *allTotalsRow
		byTool       []toolCountRow
	)
	err = withoutNestedLoops(ctx, tx, func() (err error) {
		rows, unattributed, all, byTool, err = loadActionUsers(ctx, tx, env, w, userPage{After: after, AsOf: asOf, Limit: q.Limit, First: after == nil})
		return err
	})
	if err != nil {
		return ActionUsersPage{}, err
	}
	return usersPageOf(rows, q.Limit, asOf, unattributed, all, byTool), nil
}

// ActionCalls is the logical calls of the environment, newest first (keyset on the arrival of the call's head row, then
// its span ref), for a user, the unattributed bucket or all. An unknown user gives an empty page.
//
// Two steps, both narrowed: the page of head rows comes straight from the window index, in order (for a user scope, kept
// by the user of their call); then the calls of the traces of that page (and only those) are built, and the traces are
// labelled for the conversation and the turn of each call.
func (s *Service) ActionCalls(ctx context.Context, c tenant.Context, environmentID string, q ActionsQuery) (out ActionCallPage, err error) {
	err = s.read(ctx, c, environmentID, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		if err := s.requireAgent(ctx, tx, env, q.Agent, q.From, q.To); err != nil {
			return err
		}
		out, err = readActionCalls(ctx, tx, env, q)
		return err
	})
	return out, err
}

func readActionCalls(ctx context.Context, tx db.TenantTx, env db.Environment, q ActionsQuery) (ActionCallPage, error) {
	present, err := loadSignals(ctx, tx, env)
	if err != nil {
		return ActionCallPage{}, err
	}
	userScope := q.User != "" || q.Unattributed
	if reason := actionsUnavailable(present, userScope); reason != nil {
		return ActionCallPage{Items: []ActionCall{}, Unavailable: reason}, nil
	}
	r := &headReader{tx: tx, env: env, q: q, win: headWindow{From: env.RaiseToFloor(q.From), To: q.To, Agent: nonEmpty(q.Agent)}}
	if q.Cursor != "" {
		at, ok := parseCallsCursor(q.Cursor)
		if !ok {
			return ActionCallPage{}, invalidCursor()
		}
		r.after = &at
	}
	read, err := r.readCallHeads(ctx)
	if err != nil {
		return ActionCallPage{}, err
	}
	page := read.rows
	if len(page) > q.Limit {
		page = page[:q.Limit]
	}
	out := ActionCallPage{Items: []ActionCall{}}
	switch {
	case len(read.rows) > q.Limit:
		last := page[len(page)-1]
		out.NextCursor = strp(encodeCursor(last.ReceivedAt, last.SpanRef))
	case read.resume != nil:
		out.NextCursor = strp(encodeCursor(read.resume.Time, read.resume.Ref))
	}
	if len(page) == 0 {
		return out, nil
	}
	items, err := actionCallItems(ctx, tx, env, page)
	if err != nil {
		return ActionCallPage{}, err
	}
	out.Items = items
	return out, nil
}

// placedCall is a head row with its built call and the turn, agent and conversation the labelling placed it in.
type placedCall struct {
	h            headRow
	call         *actionCallRow
	turnSpanID   *string
	conversation *string
	agentID      *string
}

// placeCalls finds the call of each head row and places it by the labels of its trace.
func placeCalls(page []headRow, calls []actionCallRow, labeled map[string]trace.Labels) []placedCall {
	callOf := map[string]*actionCallRow{}
	for i := range calls {
		for _, id := range calls[i].SpanIDs {
			callOf[calls[i].TraceID+"|"+id] = &calls[i]
		}
	}
	var places []placedCall
	for _, h := range page {
		call := callOf[h.TraceID+"|"+h.SpanID]
		if call == nil {
			continue
		}
		p := placedCall{h: h, call: call}
		labels := labeled[h.TraceID]
		if label, ok := labels.Spans[h.SpanID]; ok {
			p.turnSpanID, p.conversation = label.Turn.Value, label.Conversation.Value
		}
		p.agentID = agentOfTurn(labels, p.turnSpanID)
		places = append(places, p)
	}
	return places
}

// agentOfTurn is the agent of a turn of the labelled trace; nil when the call is in no turn.
func agentOfTurn(labels trace.Labels, turnSpanID *string) *string {
	if turnSpanID == nil {
		return nil
	}
	for _, t := range labels.Turns {
		if t.TurnSpanID == *turnSpanID {
			return t.Agent
		}
	}
	return nil
}

// actionCallItems builds the calls of the head rows of a page: the calls of their traces, placed in their turn and conversation.
func actionCallItems(ctx context.Context, tx db.TenantTx, env db.Environment, page []headRow) ([]ActionCall, error) {
	traceIDs := distinctTraces(page)
	calls, err := loadCallsOfTraces(ctx, tx, env, traceIDs)
	if err != nil {
		return nil, err
	}
	labeled, err := trace.LabelTraces(ctx, tx, env, traceIDs)
	if err != nil {
		return nil, err
	}
	places := placeCalls(page, calls, labeled)
	titles := map[string]*string{}
	for _, p := range places {
		if p.conversation == nil {
			continue
		}
		if _, done := titles[*p.conversation]; done {
			continue
		}
		if titles[*p.conversation], err = loadConversationTitle(ctx, tx, env, *p.conversation); err != nil {
			return nil, err
		}
	}
	items := make([]ActionCall, len(places))
	for i, p := range places {
		items[i] = actionCallOf(env.EnvironmentID, p.h, p.call, p.agentID, p.turnSpanID, p.conversation, titles)
	}
	return items, nil
}

// actionCallOf is the API item of a head row and its built call.
func actionCallOf(environmentID string, h headRow, call *actionCallRow, agentID, turnSpanID, conversation *string, titles map[string]*string) ActionCall {
	item := ActionCall{
		ID: h.SpanRef, TraceRef: call.TraceRef, ToolName: call.ToolName, Status: call.Status, Remote: call.Remote,
		Sides: sidesOf(call.Sides), UserRef: call.UserRef, AgentID: agentID, DurationMs: roundMs(call.DurationMs),
		OccurredAt: occurredAt(call.StartedAtText, h.ReceivedAt),
	}
	if turnSpanID != nil {
		item.TurnRef = strp(trace.TurnRefOf(h.TraceID, *turnSpanID))
	}
	if conversation != nil {
		item.ConversationKey = conversation
		item.ConversationRef = strp(trace.ConversationRefOf(environmentID, *conversation))
		item.ConversationTitle = titles[*conversation]
	}
	if call.Access != nil {
		item.Access = strp(accessOf(*call.Access))
	}
	return item
}

// occurredAt is the start of a call as ISO 8601: the start the database printed, else the arrival of its head row.
func occurredAt(started *string, received string) string {
	text := received
	if started != nil {
		text = *started
	}
	if t, ok := parsePGTime(text); ok {
		return wire.ISO(t)
	}
	return text
}

func distinctTraces(rows []headRow) []string {
	seen := map[string]bool{}
	var out []string
	for _, r := range rows {
		if !seen[r.TraceID] {
			seen[r.TraceID] = true
			out = append(out, r.TraceID)
		}
	}
	return out
}
