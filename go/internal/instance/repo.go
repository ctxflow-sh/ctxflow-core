package instance

import (
	"context"
	"fmt"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
)

// Repo holds the database access of the instance module.
type Repo struct {
	pool *db.Pool
}

// NewRepo returns a Repo that reads through pool.
func NewRepo(pool *db.Pool) *Repo {
	return &Repo{pool: pool}
}

// Ping makes a round trip to the database; it fails when it cannot be reached.
func (r *Repo) Ping(ctx context.Context) error {
	err := db.WithoutTenant(ctx, r.pool, false, func(ctx context.Context, tx db.Unscoped) error {
		_, err := New(db.Q(tx)).Ping(ctx)
		return err
	})
	if err != nil {
		return fmt.Errorf("ping database: %w", err)
	}
	return nil
}
