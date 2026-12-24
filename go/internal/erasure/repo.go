package erasure

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/ledger"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/slicesx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/semconv"
)

// SQLSTATEs the erasure functions raise on purpose.
const (
	stateNotFound   = "P0002" // no_data_found: nothing found, or no pending request
	stateDuplicate  = "23505" // unique_violation: a request for the user is already pending
	stateNotAllowed = "55000" // object_not_in_prerequisite_state: the grace period is over or the erase started
)

// assertProject is a 404 unless the project is a live project of the caller's tenant.
func assertProject(ctx context.Context, tx db.TenantTx, scope Scope) error {
	_, err := New(db.Q(tx)).FindProject(ctx, FindProjectParams{TenantID: scope.TenantID, ID: scope.ProjectID})
	if errors.Is(err, db.ErrNoRows) {
		return apierr.NewNotFound("Project not found")
	}
	if err != nil {
		return fmt.Errorf("find project: %w", err)
	}
	return nil
}

// pendingRow is the pending erasure of a user.
type pendingRow struct {
	id          string
	requestedAt time.Time
}

// readPending is the pending erasure of the user, nil when there is none.
func readPending(ctx context.Context, tx db.TenantTx, scope Scope, userID string) (*pendingRow, error) {
	row, err := New(db.Q(tx)).PendingOf(ctx, PendingOfParams{TenantID: scope.TenantID, ProjectID: scope.ProjectID, UserRef: &userID})
	if errors.Is(err, db.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read pending erasure: %w", err)
	}
	return &pendingRow{id: row.ID, requestedAt: row.RequestedAt}, nil
}

// readPendingList is the pending erasures of the project, oldest first, without the rows that lost their user ref.
func readPendingList(ctx context.Context, tx db.TenantTx, scope Scope) ([]PendingErasure, error) {
	rows, err := New(db.Q(tx)).ListPending(ctx, ListPendingParams(scope))
	if err != nil {
		return nil, fmt.Errorf("list pending erasures: %w", err)
	}
	out := make([]PendingErasure, 0, len(rows))
	for _, r := range rows {
		if r.UserRef == nil {
			continue
		}
		out = append(out, PendingErasure{
			UserID: *r.UserRef, RequestedBy: requesterName(r.RequesterName, r.RequesterEmail),
			RequestedAt: r.RequestedAt,
		})
	}
	return out, nil
}

// foundEnvironment is what was found of the user in one environment.
type foundEnvironment struct {
	id       string
	name     string
	traceIDs []string
	// scores is the scores the user gave as an end user; not counted while an erasure is pending.
	scores int
}

// readFoundTraces is what exists of the user per environment: the traces the pending erasure hides when there is one,
// else the traces the lookup finds and the scores the user gave. An environment with neither is left out.
func readFoundTraces(ctx context.Context, tx db.TenantTx, scope Scope, userID string, pending bool) ([]foundEnvironment, error) {
	q := New(db.Q(tx))
	var out []foundEnvironment
	if pending {
		rows, err := q.FoundTracesPending(ctx, FoundTracesPendingParams{TenantID: scope.TenantID, ProjectID: scope.ProjectID, UserRef: userID})
		if err != nil {
			return nil, fmt.Errorf("read the traces of the pending erasure: %w", err)
		}
		for _, r := range rows {
			out = append(out, foundEnvironment{id: r.EnvID, name: r.Environment, traceIDs: r.TraceIds})
		}
		return out, nil
	}
	rows, err := q.FoundTraces(ctx, FoundTracesParams{TenantID: scope.TenantID, ProjectID: scope.ProjectID, UserRef: userID, Keys: semconv.EndUserKeys()})
	if err != nil {
		return nil, fmt.Errorf("find the traces of the user: %w", err)
	}
	for _, r := range rows {
		if len(r.TraceIds) == 0 && r.Scores == 0 {
			continue
		}
		out = append(out, foundEnvironment{id: r.EnvID, name: r.Environment, traceIDs: r.TraceIds, scores: int(r.Scores)})
	}
	return out, nil
}

// translate gives the SQLSTATEs the erasure functions raise their domain errors; anything else is returned as it is.
func translate(err error, notFoundMessage string) error {
	switch db.ErrorCode(err) {
	case stateNotFound:
		return apierr.NewNotFound(notFoundMessage)
	case stateDuplicate:
		return apierr.NewConflict("An erasure for this user.id is already pending")
	case stateNotAllowed:
		return apierr.NewConflict("The grace period is over or the erase started: the erasure cannot be cancelled")
	default:
		return err
	}
}

// callRequest calls ctxflow_erasure_request: it records the request, lists the traces and deletes their span rows. It
// returns the environments it covered and when the request was made. 404 when nothing was found, 409 when a request for
// the user is already pending.
func callRequest(ctx context.Context, tx db.TenantTx, scope Scope, userID, requestedBy string) (environments []string, requestedAt time.Time, err error) {
	q := New(db.Q(tx))
	rows, err := q.RequestErasure(ctx, RequestErasureParams{
		TenantID: scope.TenantID, ProjectID: scope.ProjectID, UserRef: userID, RequestedBy: requestedBy, Keys: semconv.EndUserKeys(),
	})
	if err != nil {
		return nil, time.Time{}, translate(err, "Nothing found for this user.id")
	}
	// No row for a user that only scores name, so the time is read from the request itself.
	pending, err := readPending(ctx, tx, scope, userID)
	if err != nil {
		return nil, time.Time{}, err
	}
	if pending != nil {
		requestedAt = pending.requestedAt
	}
	for _, r := range rows {
		environments = append(environments, r.EnvironmentID)
	}
	return environments, requestedAt, nil
}

// readErasureTraces returns, by environment, the traces of a request; withArrivals adds those of its user that the next
// step will list.
func readErasureTraces(ctx context.Context, tx db.TenantTx, id string, withArrivals bool) (map[string][]string, error) {
	rows, err := New(db.Q(tx)).ListErasureTraces(ctx, ListErasureTracesParams{ErasureID: id, WithArrivals: withArrivals})
	if err != nil {
		return nil, fmt.Errorf("list the traces of the erasure: %w", err)
	}
	return slicesx.Group(rows, func(r ListErasureTracesRow) (string, string) { return r.EnvironmentID, r.TraceID }), nil
}

// callCancel calls ctxflow_erasure_cancel and returns the environments it covered. 404 without a pending request,
// 409 once the grace period is over or the erase started.
func callCancel(ctx context.Context, tx db.TenantTx, scope Scope, userID, cancelledBy string) ([]string, error) {
	ids, err := New(db.Q(tx)).CancelErasure(ctx, CancelErasureParams{
		TenantID: scope.TenantID, ProjectID: scope.ProjectID, UserRef: userID, CancelledBy: cancelledBy,
	})
	if err != nil {
		return nil, translate(err, "No pending erasure for this user.id")
	}
	return ids, nil
}

// lockErasures serializes the requests, cancellations and closings of a project until the transaction ends.
func lockErasures(ctx context.Context, tx db.TenantTx, projectID string) error {
	if err := New(db.Q(tx)).LockProjectErasures(ctx, projectID); err != nil {
		return fmt.Errorf("lock the erasures of the project: %w", err)
	}
	return nil
}

// readScoredConversations returns, by environment, the conversations that have a score; onlyEnded keeps those with no
// span left.
func readScoredConversations(ctx context.Context, tx db.TenantTx, scope Scope, environments []string, onlyEnded bool) (map[string][]string, error) {
	rows, err := New(db.Q(tx)).ListScoredConversations(ctx, ListScoredConversationsParams{
		TenantID: scope.TenantID, ProjectID: scope.ProjectID, EnvironmentIds: environments, OnlyEnded: onlyEnded,
	})
	if err != nil {
		return nil, fmt.Errorf("list the scored conversations: %w", err)
	}
	return slicesx.Group(rows, func(r ListScoredConversationsRow) (string, string) { return r.EnvironmentID, r.ConversationRef }), nil
}

// readPendingTraces returns the traces of the environment that the pending requests other than closingID hide.
func readPendingTraces(ctx context.Context, tx db.TenantTx, scope Scope, environmentID, closingID string) ([]string, error) {
	ids, err := New(db.Q(tx)).ListPendingTraces(ctx, ListPendingTracesParams{
		TenantID: scope.TenantID, ProjectID: scope.ProjectID, EnvironmentID: environmentID, ClosingID: closingID,
	})
	if err != nil {
		return nil, fmt.Errorf("list the pending traces: %w", err)
	}
	return ids, nil
}

// deleteUserConversationScores deletes every score of the conversations, by environment, and returns how many.
func deleteUserConversationScores(ctx context.Context, tx db.TenantTx, scope Scope, conversations map[string][]string) (int64, error) {
	var deleted int64
	for environmentID, refs := range conversations {
		n, err := New(db.Q(tx)).DeleteScoresOfUserConversations(ctx, DeleteScoresOfUserConversationsParams{
			TenantID: scope.TenantID, ProjectID: scope.ProjectID, EnvironmentID: environmentID, ConversationRefs: refs,
		})
		if err != nil {
			return 0, fmt.Errorf("delete the scores of the user's conversations: %w", err)
		}
		deleted += n
	}
	return deleted, nil
}

// addScores adds scores to the counts of the pending request.
func addScores(ctx context.Context, tx db.TenantTx, id string, scores int64) error {
	if err := New(db.Q(tx)).AddErasureScores(ctx, AddErasureScoresParams{ID: id, Scores: scores}); err != nil {
		return fmt.Errorf("count the deleted scores: %w", err)
	}
	return nil
}

// readTraceConversations returns the conversations that the spans of the traces name, read from the ledger.
func readTraceConversations(ctx context.Context, tx db.TenantTx, scope Scope, environmentID string, traceIDs []string) ([]string, error) {
	env := db.Environment{TenantID: scope.TenantID, ProjectID: scope.ProjectID, EnvironmentID: environmentID}
	refs, err := db.TraceConversations(ctx, tx, env, traceIDs)
	if err != nil {
		return nil, fmt.Errorf("read the conversations of the traces: %w", err)
	}
	return refs, nil
}

// deleteScoresOf deletes the scores of the conversations and returns how many.
func deleteScoresOf(ctx context.Context, tx db.TenantTx, scope Scope, environmentID string, refs []string) (int64, error) {
	n, err := New(db.Q(tx)).DeleteConversationScores(ctx, DeleteConversationScoresParams{
		TenantID: scope.TenantID, ProjectID: scope.ProjectID, EnvironmentID: environmentID, ConversationRefs: refs,
	})
	if err != nil {
		return 0, fmt.Errorf("delete conversation scores: %w", err)
	}
	return n, nil
}

// due is a request past its grace period.
type due struct {
	id        string
	tenantID  string
	projectID string
}

func readDue(ctx context.Context, tx db.Unscoped, limit int32) ([]due, error) {
	rows, err := New(db.Q(tx)).ListDueErasures(ctx, limit)
	if err != nil {
		return nil, fmt.Errorf("list due erasures: %w", err)
	}
	out := make([]due, len(rows))
	for i, r := range rows {
		out[i] = due{id: r.ID, tenantID: r.TenantID, projectID: r.ProjectID}
	}
	return out, nil
}

// runStep does one bounded step of an erasure: complete once nothing is left.
func runStep(ctx context.Context, tx db.Handle, id string, batch int32) (rows int64, complete bool, err error) {
	row, err := New(db.Q(tx)).ErasureStep(ctx, ErasureStepParams{ID: id, Batch: batch, Keys: semconv.EndUserKeys()})
	if err != nil {
		return 0, false, fmt.Errorf("erasure step: %w", err)
	}
	return row.RowsDone, row.Complete, nil
}

// finish closes the request; false when a span arrived since the last step.
func finish(ctx context.Context, tx db.TenantTx, id string, conversationScores int64) (bool, error) {
	done, err := New(db.Q(tx)).FinishErasure(ctx, FinishErasureParams{ID: id, ConversationScores: conversationScores})
	if err != nil {
		return false, fmt.Errorf("finish erasure: %w", err)
	}
	return done, nil
}

// chainOf is the chain of one environment of the scope.
func chainOf(scope Scope, environmentID string) ledger.Context {
	return ledger.Context{TenantID: scope.TenantID, ProjectID: scope.ProjectID, EnvironmentID: environmentID}
}
