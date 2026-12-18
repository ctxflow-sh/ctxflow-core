package projects

import (
	"context"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
)

// Service holds the use cases of the projects module.
type Service struct {
	pool *db.Pool
}

// NewService returns a Service that works on pool.
func NewService(pool *db.Pool) *Service {
	return &Service{pool: pool}
}

// List returns the projects of the caller's tenant, newest first; a caller limited to one project gets only it.
func (s *Service) List(ctx context.Context, c db.Caller) (out []Project, err error) {
	err = db.WithTenant(ctx, s.pool, c.TenantID, db.Options{Snapshot: true}, func(ctx context.Context, tx db.TenantTx) error {
		out, err = list(ctx, tx, c.TenantID, c.ProjectID)
		return err
	})
	return out, err
}

// Get returns one project of the caller's tenant, or a NOT_FOUND domain error.
func (s *Service) Get(ctx context.Context, c db.Caller, projectID string) (out Project, err error) {
	err = db.WithTenant(ctx, s.pool, c.TenantID, db.Options{Snapshot: true}, func(ctx context.Context, tx db.TenantTx) error {
		out, err = find(ctx, tx, c.TenantID, projectID)
		return err
	})
	return out, err
}
