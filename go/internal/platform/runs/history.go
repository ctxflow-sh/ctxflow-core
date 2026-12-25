package runs

import (
	"context"
	"fmt"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
)

// HistoryKind is the periodic kind that deletes old executions.
const HistoryKind = "runs.history"

// RegisterHistory registers the periodic kind that keeps the history of executions for the given number of days: it
// deletes the finished executions that ended earlier, never an active one and never the latest finished one of each kind
// and scope.
// The executions of an environment, a project or an organization are also deleted with it, by its purge.
func RegisterHistory(r *Runner, days int) (*Registered[struct{}, cleanupCursor, CleanupResult], error) {
	if days < 1 {
		return nil, fmt.Errorf("runs: the history is kept for at least one day, got %d", days)
	}
	return RegisterCleanup(r, HistoryKind, func(ctx context.Context, tx db.Unscoped, limit int) (int64, error) {
		return trimHistory(ctx, tx, days, limit)
	})
}
