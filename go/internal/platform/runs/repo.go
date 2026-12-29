package runs

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/ptrx"
)

// The database access of the package: every statement of the table job_execution and of the queue.

// addExecution queues an execution; it reports false when one of the kind and scope is already active.
func addExecution(ctx context.Context, h db.Handle, id, kind string, s Scope, input []byte, phaseCount int, requestedBy string) (bool, error) {
	_, err := New(db.Q(h)).InsertExecution(ctx, InsertExecutionParams{
		ID: id, Kind: kind, TenantID: ptrx.NilIfZero(s.TenantID), ProjectID: ptrx.NilIfZero(s.ProjectID),
		EnvironmentID: ptrx.NilIfZero(s.EnvironmentID), Input: input, PhaseCount: int64(phaseCount), RequestedBy: ptrx.NilIfZero(requestedBy),
	})
	if errors.Is(err, db.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("insert execution: %w", err)
	}
	return true, nil
}

// found passes a row through and wraps a failure that is not "no row" (which the caller tests with db.ErrNoRows).
func found[T any](row T, err error) (T, error) {
	if err != nil && !errors.Is(err, db.ErrNoRows) {
		return row, fmt.Errorf("read execution row: %w", err)
	}
	return row, err
}

// activeExecution is the queued or running execution of the kind in the scope.
func activeExecution(ctx context.Context, h db.Handle, kind string, s Scope) (JobExecution, error) {
	return found(New(db.Q(h)).GetActiveExecution(ctx, GetActiveExecutionParams{
		Kind: kind, TenantID: s.TenantID, ProjectID: s.ProjectID, EnvironmentID: s.EnvironmentID,
	}))
}

// readExecution is the execution with the id in the scope: db.ErrNoRows when it does not exist or is of another scope.
func readExecution(ctx context.Context, h db.Handle, id string, s Scope) (JobExecution, error) {
	row, err := found(New(db.Q(h)).GetExecution(ctx, id))
	if err == nil && rowScope(row) != s {
		return JobExecution{}, db.ErrNoRows
	}
	return row, err
}

// rowScope is the scope a row belongs to.
func rowScope(row JobExecution) Scope {
	return Scope{TenantID: ptrx.Or(row.TenantID), ProjectID: ptrx.Or(row.ProjectID), EnvironmentID: ptrx.Or(row.EnvironmentID)}
}

func lockRow(ctx context.Context, h db.Handle, id string) (JobExecution, error) {
	return found(New(db.Q(h)).LockExecution(ctx, id))
}

// readExecutions lists the executions of a scope with the query that reads its part of the scope index.
func readExecutions(ctx context.Context, h db.Handle, s Scope, kind string, limit int) ([]JobExecution, error) {
	q := New(db.Q(h))
	var rows []JobExecution
	var err error
	if s.Level() == Instance {
		rows, err = q.ListInstanceExecutions(ctx, ListInstanceExecutionsParams{Kind: ptrx.NilIfZero(kind), RowLimit: int64(limit)})
	} else {
		rows, err = q.ListEnvironmentExecutions(ctx, ListEnvironmentExecutionsParams{
			TenantID: &s.TenantID, ProjectID: &s.ProjectID, EnvironmentID: &s.EnvironmentID, Kind: ptrx.NilIfZero(kind), RowLimit: int64(limit),
		})
	}
	if err != nil {
		return nil, fmt.Errorf("list executions: %w", err)
	}
	return rows, nil
}

// stored is what a step leaves in the execution row.
type stored struct {
	cursor, note, result []byte
	phase                string
	phaseIndex           int
	phaseCount           int
	done                 int64
	total                *int64
}

// writeProgress writes the progress of a step; final closes the execution as succeeded.
func writeProgress(ctx context.Context, h db.Handle, id string, s stored, final bool) error {
	err := New(db.Q(h)).StoreProgress(ctx, StoreProgressParams{
		ID: id, Final: final, Cursor: s.cursor, Result: s.result, Phase: ptrx.NilIfZero(s.phase), PhaseIndex: int64(s.phaseIndex),
		PhaseCount: int64(s.phaseCount), Done: s.done, Total: s.total, Note: s.note,
	})
	if err != nil {
		return fmt.Errorf("store progress: %w", err)
	}
	return nil
}

func storeFailure(ctx context.Context, h db.Handle, id string, attempts int, message string, final bool) error {
	err := New(db.Q(h)).RecordFailure(ctx, RecordFailureParams{ID: id, Final: final, Attempts: int64(attempts), Error: &message})
	if err != nil {
		return fmt.Errorf("record failure: %w", err)
	}
	return nil
}

// findScope finds the scope of an execution from its id (it crosses tenants); ok is false for an unknown id.
func findScope(ctx context.Context, h db.Handle, id string) (s Scope, ok bool, err error) {
	row, err := New(db.Q(h)).ExecutionScope(ctx, id)
	if errors.Is(err, db.ErrNoRows) {
		return Scope{}, false, nil
	}
	if err != nil {
		return Scope{}, false, fmt.Errorf("find execution scope: %w", err)
	}
	return Scope(row), true, nil
}

// trimHistory deletes up to limit old finished executions (see ctxflow_job_execution_trim).
func trimHistory(ctx context.Context, h db.Handle, days, limit int) (int64, error) {
	n, err := New(db.Q(h)).TrimExecutions(ctx, TrimExecutionsParams{Days: int64(days), RowLimit: int64(limit)})
	if err != nil {
		return 0, fmt.Errorf("trim executions: %w", err)
	}
	return n, nil
}

// dueQueueRun is the earliest due time of a queued step, nil when the queue is empty.
func dueQueueRun(ctx context.Context, h db.Handle, queues []string) (*time.Time, error) {
	t, err := New(db.Q(h)).NextQueuedRun(ctx, queues)
	if errors.Is(err, db.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read next queued run: %w", err)
	}
	return &t, nil
}

// storeClaim reserves the execution for external work and returns the time that identifies the claim.
func storeClaim(ctx context.Context, h db.Handle, id string, total *int64) (time.Time, error) {
	at, err := New(db.Q(h)).ClaimStep(ctx, ClaimStepParams{ID: id, Total: total})
	if err != nil {
		return time.Time{}, fmt.Errorf("claim step: %w", err)
	}
	return *at, nil
}

// countQueuedFailures sets the failure count and the last error of a queue row.
func countQueuedFailures(ctx context.Context, h db.Handle, jobID string, errorCount int, lastError string) error {
	err := New(db.Q(h)).MarkQueuedStep(ctx, MarkQueuedStepParams{JobID: jobID, ErrorCount: int64(errorCount), LastError: &lastError})
	if err != nil {
		return fmt.Errorf("mark queued step: %w", err)
	}
	return nil
}

// requeueStep makes a queue row due now.
func requeueStep(ctx context.Context, h db.Handle, jobID string, errorCount int) error {
	err := New(db.Q(h)).ReleaseQueuedStep(ctx, ReleaseQueuedStepParams{JobID: jobID, ErrorCount: int64(errorCount), RunAt: time.Now()})
	if err != nil {
		return fmt.Errorf("release queued step: %w", err)
	}
	return nil
}

// dropQueuedStep removes a queue row; found is false when it was not there any more.
func dropQueuedStep(ctx context.Context, h db.Handle, jobID string) (found bool, err error) {
	n, err := New(db.Q(h)).DeleteQueuedStep(ctx, jobID)
	if err != nil {
		return false, fmt.Errorf("delete queued step: %w", err)
	}
	return n == 1, nil
}

// claimExpiry is the earliest due time of a queued row that covers external work, nil when there is none.
func claimExpiry(ctx context.Context, h db.Handle, queues []string) (*time.Time, error) {
	t, err := New(db.Q(h)).NextClaimExpiry(ctx, NextClaimExpiryParams{Queues: queues, Priority: int64(claimPriority)})
	if errors.Is(err, db.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read next claim expiry: %w", err)
	}
	return &t, nil
}
