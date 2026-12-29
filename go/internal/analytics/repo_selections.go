package analytics

import (
	"context"
	"fmt"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/slicesx"
)

// loadSelectionSteps reads up to limit rows of the selection steps of [from, to) after offset, as of asOf.
func loadSelectionSteps(ctx context.Context, tx db.TenantTx, env db.Environment, from, to, asOf time.Time, offset, limit int) ([]SelectionStepRow, error) {
	rows, err := New(db.Q(tx)).SelectionSteps(ctx, SelectionStepsParams{
		RowOffset: int64(offset), RowLimit: int64(limit),
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID,
		ReceivedFloor: env.ReceivedFrom(), RangeFrom: env.RaiseToFloor(from), RangeTo: to, AsOf: asOf,
	})
	if err != nil {
		return nil, fmt.Errorf("selection steps: %w", err)
	}
	return slicesx.Map(rows, selectionStepRowOf), nil
}

// selectionStepRowOf is a row of the query with its discard rate.
func selectionStepRowOf(r SelectionStepsRow) SelectionStepRow {
	return SelectionStepRow{
		Step: r.Step, Reason: r.Reason, Calls: int(r.Calls), FailedCalls: int(r.FailedCalls),
		CallsWithoutInput: int(r.CallsWithoutInput), CallsWithoutOutput: int(r.CallsWithoutOutput),
		Received: int(r.Received), Discarded: int(r.Discarded), Rate: discardRate(int(r.Discarded), int(r.Received)),
	}
}
