package analytics

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

// The reads of the actions readers. Each is pinned by the chain key and the retention floor, and narrowed by what the
// caller already has (the window, the traces of a page).

// toolTargetsWindow is the window of a targets read: from raised to the retention floor.
type toolTargetsWindow struct {
	From, To time.Time
	Agent    *string
}

// loadToolTargets is a page of the destinations of one tool: the lines from the offset to the end.
func loadToolTargets(ctx context.Context, tx db.TenantTx, env db.Environment, w toolTargetsWindow, tool string, offset, limit int) ([]targetRow, error) {
	row, err := New(db.Q(tx)).ToolTargets(ctx, ToolTargetsParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, FromAt: w.From, ToAt: w.To,
		Agent: w.Agent, Floor: env.ReceivedFrom(), ToolName: tool, TargetOffset: wire.Int32(offset), TargetEnd: wire.Int32(offset + limit),
	})
	if err != nil {
		return nil, fmt.Errorf("tool targets: %w", err)
	}
	var targets []targetRow
	if err := json.Unmarshal([]byte(row), &targets); err != nil {
		return nil, fmt.Errorf("tool targets: %w", err)
	}
	return targets, nil
}

// loadArrivalHead is the latest arrival of the environment, in milliseconds.
func loadArrivalHead(ctx context.Context, tx db.TenantTx, env db.Environment) (int64, error) {
	head, err := New(db.Q(tx)).ActionArrivalHead(ctx, ActionArrivalHeadParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, FloorAt: env.ReceivedFrom(),
	})
	if err != nil {
		return 0, fmt.Errorf("action arrival head: %w", err)
	}
	return head, nil
}

// userPage is the position of a page of users and its size.
type userPage struct {
	After *usersCursor
	AsOf  int64
	Limit int
	First bool
}

// loadActionUsers is the users of the slice (one row past the limit), the unattributed bucket and, on the first page, the
// totals of the slice and its busiest tools.
func loadActionUsers(ctx context.Context, tx db.TenantTx, env db.Environment, w omissionWindow, p userPage) (rows []userTotalsRow, unattributed totalsRow, all *allTotalsRow, byTool []toolCountRow, err error) {
	params := ActionUsersParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, FromAt: w.From, ToAt: w.To,
		Agent: w.Agent, Floor: env.ReceivedFrom(), AsOfBefore: time.UnixMilli(p.AsOf + 1).UTC(),
		RowLimit: wire.Int32(p.Limit + 1), First: p.First, TopTools: topTools,
	}
	if p.After != nil {
		n, user := wire.Int32(p.After.Calls), p.After.User
		params.AfterN, params.AfterUser = &n, &user
	}
	row, err := New(db.Q(tx)).ActionUsers(ctx, params)
	if err != nil {
		return nil, totalsRow{}, nil, nil, fmt.Errorf("action users: %w", err)
	}
	if err := json.Unmarshal([]byte(row.UserRows), &rows); err != nil {
		return nil, totalsRow{}, nil, nil, fmt.Errorf("action users: %w", err)
	}
	if err := json.Unmarshal([]byte(row.Unattributed), &unattributed); err != nil {
		return nil, totalsRow{}, nil, nil, fmt.Errorf("action users: %w", err)
	}
	if p.First {
		all = &allTotalsRow{}
		if err := json.Unmarshal([]byte(row.AllTotals), all); err != nil {
			return nil, totalsRow{}, nil, nil, fmt.Errorf("action users: %w", err)
		}
		if err := json.Unmarshal([]byte(row.ByTool), &byTool); err != nil {
			return nil, totalsRow{}, nil, nil, fmt.Errorf("action users: %w", err)
		}
	}
	return rows, unattributed, all, byTool, nil
}

// headScope narrows a read of head rows: the newest activity rows of the window (step one of the agent read) or the
// window itself, and the traces, the arrival range and the user the read is limited to.
type headScope struct {
	Top      bool
	TraceIDs []string
	RecvGE   *string
	RecvLT   *string
	User     *string
}

// headWindow is the window and the agent of the head rows.
type headWindow struct {
	From, To time.Time
	Agent    *string
}

// loadHeads is the first n head rows of the scope in page order after `at`.
func loadHeads(ctx context.Context, tx db.TenantTx, env db.Environment, w headWindow, sc headScope, n int, at *keyset) ([]headRow, error) {
	q := New(db.Q(tx))
	var afterTime, afterRef *string
	if at != nil {
		afterTime, afterRef = &at.Time, &at.Ref
	}
	if sc.Top {
		rows, err := q.ActionHeadsNewest(ctx, ActionHeadsNewestParams{
			TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, FromAt: w.From, ToAt: w.To,
			FloorAt: env.ReceivedFrom(), Agent: w.Agent, AfterTime: afterTime, AfterRef: afterRef, AtOrBefore: afterTime,
			ScanRows: agentTopRows, RowLimit: wire.Int32(n),
		})
		if err != nil {
			return nil, fmt.Errorf("action heads: %w", err)
		}
		return mapRows(rows, func(r ActionHeadsNewestRow) headRow { return headRow(r) }), nil
	}
	rows, err := q.ActionHeads(ctx, ActionHeadsParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, FromAt: w.From, ToAt: w.To,
		FloorAt: env.ReceivedFrom(), Agent: w.Agent, AfterTime: afterTime, AfterRef: afterRef, RecvGe: sc.RecvGE, RecvLt: sc.RecvLT,
		TraceIds: sc.TraceIDs, User: sc.User, RowLimit: wire.Int32(n),
	})
	if err != nil {
		return nil, fmt.Errorf("action heads: %w", err)
	}
	return mapRows(rows, func(r ActionHeadsRow) headRow { return headRow(r) }), nil
}

// agentCandidate is a tool row of a trace that holds an agent span of the asked agent containing it in time.
type agentCandidate struct {
	TraceID    string
	ReceivedAt string
}

// loadAgentCandidates is the newest candidate rows of the window below the bounds, with the ties of the last.
func loadAgentCandidates(ctx context.Context, tx db.TenantTx, env db.Environment, w headWindow, agent string, le, lt *string, batch int) ([]agentCandidate, error) {
	rows, err := New(db.Q(tx)).ActionAgentCandidates(ctx, ActionAgentCandidatesParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, FromAt: w.From, ToAt: w.To,
		Agent: agent, BoundLe: le, BoundLt: lt, Batch: wire.Int32(batch),
	})
	if err != nil {
		return nil, fmt.Errorf("action candidates: %w", err)
	}
	return mapRows(rows, func(r ActionAgentCandidatesRow) agentCandidate { return agentCandidate(r) }), nil
}

// loadCallsOfTraces is the logical calls of the traces of a page, with what each did and its user.
func loadCallsOfTraces(ctx context.Context, tx db.TenantTx, env db.Environment, traceIDs []string) ([]actionCallRow, error) {
	rows, err := New(db.Q(tx)).ActionCallsOfTraces(ctx, ActionCallsOfTracesParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, FloorAt: env.ReceivedFrom(), TraceIds: traceIDs,
	})
	if err != nil {
		return nil, fmt.Errorf("action calls: %w", err)
	}
	return decodeRows[actionCallRow](rows, "action calls")
}

// loadCallUsers is the user of each logical call of the traces.
func loadCallUsers(ctx context.Context, tx db.TenantTx, env db.Environment, traceIDs []string) ([]actionCallUserRow, error) {
	rows, err := New(db.Q(tx)).ActionCallUsers(ctx, ActionCallUsersParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, FloorAt: env.ReceivedFrom(), TraceIds: traceIDs,
	})
	if err != nil {
		return nil, fmt.Errorf("action call users: %w", err)
	}
	return decodeRows[actionCallUserRow](rows, "action call users")
}

// decodeRows reads rows that the statement returned as JSON text.
func decodeRows[T any](rows []string, what string) ([]T, error) {
	out := make([]T, len(rows))
	for i, r := range rows {
		if err := json.Unmarshal([]byte(r), &out[i]); err != nil {
			return nil, fmt.Errorf("%s: %w", what, err)
		}
	}
	return out, nil
}

// loadConversationTitle is the title the conversation declared; nil when it declared none.
func loadConversationTitle(ctx context.Context, tx db.TenantTx, env db.Environment, key string) (*string, error) {
	title, err := New(db.Q(tx)).ActionConversationTitle(ctx, ActionConversationTitleParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, FloorAt: env.ReceivedFrom(), ConversationKey: key,
	})
	if errors.Is(err, db.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("conversation title: %w", err)
	}
	return title, nil
}
