package alerts

import (
	"context"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/runs"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

const (
	// PurgeKind is the periodic kind that deletes the alerting history past keeping.
	PurgeKind = "alerts.purge"
	// keptDays is how long closed episodes and finished deliveries are kept.
	keptDays = 90
)

// RegisterPurge registers the periodic kind that deletes, across organizations, the episodes closed and the deliveries
// finished longer ago than they are kept.
func RegisterPurge(r *runs.Runner) error {
	_, err := runs.RegisterCleanup(r, PurgeKind, func(ctx context.Context, tx db.Unscoped, limit int) (int64, error) {
		return purgeHistory(ctx, tx, wire.Int32(limit), keptDays)
	})
	return err
}
