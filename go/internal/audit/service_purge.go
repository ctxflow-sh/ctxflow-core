package audit

import (
	"context"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/limits"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/runs"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

const (
	// PurgeKind is the periodic kind that deletes the trail past its retention.
	PurgeKind     = "audit.purge"
	purgeInterval = 24 * time.Hour
	// purgeBatch is how many rows a step deletes.
	purgeBatch = 1000
)

// LimitSource gives the effective value of a limit of an organization.
type LimitSource interface {
	OrgLimit(ctx context.Context, tenantID string, name limits.Name) (float64, bool, error)
}

// purgeCursor is the organizations done (their ids up to After) and the rows deleted.
type purgeCursor struct {
	After   string `json:"after"`
	Deleted int64  `json:"deleted"`
}

// RegisterPurge registers the daily kind that deletes, organization by organization, the rows older than the
// audit.retention_days of each. A step deletes one batch of one organization.
func RegisterPurge(r *runs.Runner, source LimitSource) error {
	_, err := runs.Register(r, runs.Kind[struct{}, purgeCursor, runs.CleanupResult]{
		Name:     PurgeKind,
		Level:    runs.Instance,
		Interval: purgeInterval,
		Step: func(ctx context.Context, tx runs.Tx, in runs.StepInput[struct{}, purgeCursor]) (runs.StepResult[purgeCursor, runs.CleanupResult], error) {
			return purgeStep(ctx, tx, source, in.Cursor)
		},
	})
	return err
}

func purgeStep(ctx context.Context, tx runs.Tx, source LimitSource, at *purgeCursor) (out runs.StepResult[purgeCursor, runs.CleanupResult], err error) {
	u, err := tx.Instance()
	if err != nil {
		return out, err
	}
	var cursor purgeCursor
	if at != nil {
		cursor = *at
	}
	tenantID, err := readNextTenant(ctx, u, cursor.After)
	if err != nil {
		return out, err
	}
	var deleted int64
	if tenantID != "" {
		days, limited, err := source.OrgLimit(ctx, tenantID, limits.AuditRetentionDays)
		if err != nil {
			return out, err
		}
		if limited {
			deleted, err = deleteEvents(ctx, u, PurgeEventsParams{TenantID: tenantID, Days: wire.Int32(int(days)), RowLimit: purgeBatch})
			if err != nil {
				return out, err
			}
		}
		// A full batch leaves the organization to the next step.
		if deleted < purgeBatch {
			cursor.After = tenantID
		}
	}
	cursor.Deleted += deleted
	out.Done, out.Cursor = cursor.Deleted, cursor
	out.Finished, out.Result = tenantID == "", runs.CleanupResult{Deleted: cursor.Deleted}
	return out, nil
}
