package runs

import (
	"context"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
)

const (
	// cleanupInterval is the time between two clean-ups.
	cleanupInterval = 24 * time.Hour
	// cleanupBatch is how many rows a step of a clean-up deletes.
	cleanupBatch = 1000
)

type cleanupCursor struct {
	Deleted int64 `json:"deleted"`
}

// CleanupResult is the result of a clean-up.
type CleanupResult struct {
	Deleted int64 `json:"deleted"`
}

// DeleteFunc deletes up to limit rows in the transaction of a step and returns how many it deleted; fewer than limit
// means that none is left.
type DeleteFunc func(ctx context.Context, tx db.Unscoped, limit int) (int64, error)

// RegisterCleanup registers a periodic kind of the instance that runs once a day and calls remove, one step per batch,
// until nothing is left to delete.
func RegisterCleanup(r *Runner, name string, remove DeleteFunc) (*Registered[struct{}, cleanupCursor, CleanupResult], error) {
	return Register(r, Kind[struct{}, cleanupCursor, CleanupResult]{
		Name:     name,
		Level:    Instance,
		Interval: cleanupInterval,
		Step: func(ctx context.Context, tx Tx, in StepInput[struct{}, cleanupCursor]) (StepResult[cleanupCursor, CleanupResult], error) {
			u, err := tx.Instance()
			if err != nil {
				return StepResult[cleanupCursor, CleanupResult]{}, err
			}
			var total int64
			if in.Cursor != nil {
				total = in.Cursor.Deleted
			}
			n, err := remove(ctx, u, cleanupBatch)
			if err != nil {
				return StepResult[cleanupCursor, CleanupResult]{}, err
			}
			total += n
			return StepResult[cleanupCursor, CleanupResult]{
				Done:     total,
				Cursor:   cleanupCursor{Deleted: total},
				Finished: n < cleanupBatch,
				Result:   CleanupResult{Deleted: total},
			}, nil
		},
	})
}
