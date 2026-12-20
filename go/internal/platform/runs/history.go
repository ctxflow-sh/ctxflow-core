package runs

import (
	"context"
	"fmt"
	"time"
)

// HistoryKind is the periodic kind that deletes old executions.
const HistoryKind = "runs.history"

const (
	// historyInterval is the time between two clean-ups.
	historyInterval = 24 * time.Hour
	// historyBatch is how many executions a step deletes.
	historyBatch = 1000
)

type historyCursor struct {
	Deleted int64 `json:"deleted"`
}

// HistoryResult is the result of a clean-up.
type HistoryResult struct {
	Deleted int64 `json:"deleted"`
}

// RegisterHistory registers the periodic kind that keeps the history of executions for the given number of days: it
// deletes the finished executions that ended earlier, never an active one and never the latest finished one of each kind
// and scope, in steps of historyBatch rows.
// The executions of an environment, a project or an organization are also deleted with it, by its purge.
func RegisterHistory(r *Runner, days int) (*Registered[struct{}, historyCursor, HistoryResult], error) {
	if days < 1 {
		return nil, fmt.Errorf("runs: the history is kept for at least one day, got %d", days)
	}
	return Register(r, Kind[struct{}, historyCursor, HistoryResult]{
		Name:     HistoryKind,
		Level:    Instance,
		Interval: historyInterval,
		Step: func(ctx context.Context, tx Tx, in StepInput[struct{}, historyCursor]) (StepResult[historyCursor, HistoryResult], error) {
			u, err := tx.Instance()
			if err != nil {
				return StepResult[historyCursor, HistoryResult]{}, err
			}
			var total int64
			if in.Cursor != nil {
				total = in.Cursor.Deleted
			}
			n, err := trimHistory(ctx, u, days, historyBatch)
			if err != nil {
				return StepResult[historyCursor, HistoryResult]{}, err
			}
			total += n
			return StepResult[historyCursor, HistoryResult]{
				Done:     total,
				Cursor:   historyCursor{Deleted: total},
				Finished: n < historyBatch,
				Result:   HistoryResult{Deleted: total},
			}, nil
		},
	})
}
