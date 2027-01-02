package audit

import (
	"context"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/projectscope"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
)

// Change is a change that records itself with rec, in its transaction.
type Change func(ctx context.Context, tx db.TenantTx, rec Recorder) error

// InTenant runs change in a transaction of the organization, with its recorder read before it (see Source).
func InTenant(ctx context.Context, src Source, pool *db.Pool, tenantID string, actor Actor, o db.Options, change Change) error {
	rec, err := src.For(ctx, tenantID, actor)
	if err != nil {
		return err
	}
	return db.WithTenant(ctx, pool, tenantID, o, func(ctx context.Context, tx db.TenantTx) error { return change(ctx, tx, rec) })
}

// InProject runs change in a transaction on a live project of the caller, as projectscope.Run does, with the recorder
// of the organization read before it.
func InProject(ctx context.Context, src Source, pool *db.Pool, c tenant.Context, projectID string, change Change) error {
	rec, err := src.For(ctx, c.TenantID, ActorOf(c))
	if err != nil {
		return err
	}
	return projectscope.Run(ctx, pool, c, projectID, false, func(ctx context.Context, tx db.TenantTx) error {
		return change(ctx, tx, rec)
	})
}
