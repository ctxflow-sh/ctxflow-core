package projects

import (
	"context"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/domainerr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
)

// Service holds the use cases of the projects module.
type Service struct {
	pool *db.Pool
}

// NewService returns a Service that works on pool.
func NewService(pool *db.Pool) *Service {
	return &Service{pool: pool}
}

// options is the transaction of a caller: read-only, and limited to the caller's project when it has one.
func options(c tenant.Context) db.Options {
	return db.Options{Snapshot: true, LimitProjectID: c.ProjectID}
}

// List returns the projects of the caller's tenant, newest first; a caller limited to one project gets only it.
func (s *Service) List(ctx context.Context, c tenant.Context) (out []Project, err error) {
	err = db.WithTenant(ctx, s.pool, c.TenantID, options(c), func(ctx context.Context, tx db.TenantTx) error {
		out, err = list(ctx, tx, c.TenantID, c.ProjectID)
		return err
	})
	return out, err
}

// Get returns one project of the caller's tenant, or a NOT_FOUND domain error. A caller limited to one project gets
// NOT_FOUND for any other, the same answer as for a project that does not exist.
func (s *Service) Get(ctx context.Context, c tenant.Context, projectID string) (out Project, err error) {
	if !c.CanSee(projectID) {
		return Project{}, domainerr.NotFound("Project not found")
	}
	err = db.WithTenant(ctx, s.pool, c.TenantID, options(c), func(ctx context.Context, tx db.TenantTx) error {
		out, err = find(ctx, tx, c.TenantID, projectID)
		return err
	})
	return out, err
}
