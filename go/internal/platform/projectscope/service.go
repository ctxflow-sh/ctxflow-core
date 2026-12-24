// Package projectscope runs a use case on one project of the caller.
package projectscope

import (
	"context"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
)

// Run runs fn in a transaction on a live project of the caller; NOT_FOUND for any other project. A snapshot
// transaction only reads.
func Run(ctx context.Context, pool *db.Pool, c tenant.Context, projectID string, snapshot bool, fn func(context.Context, db.TenantTx) error) error {
	scope := db.Options{Snapshot: snapshot, ProjectID: projectID, LimitProjectID: c.ProjectID}
	return db.WithTenant(ctx, pool, c.TenantID, scope, func(ctx context.Context, tx db.TenantTx) error {
		err := require(ctx, tx, c.TenantID, projectID)
		if err == nil {
			err = fn(ctx, tx)
		}
		return err
	})
}
