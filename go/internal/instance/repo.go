package instance

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Repo holds the database access of the instance module.
type Repo struct {
	pool *pgxpool.Pool
}

// NewRepo returns a Repo that reads through pool.
func NewRepo(pool *pgxpool.Pool) *Repo {
	return &Repo{pool: pool}
}

// Ping makes a round trip to the database; it fails when it cannot be reached.
func (r *Repo) Ping(ctx context.Context) error {
	var one int
	if err := r.pool.QueryRow(ctx, "select 1").Scan(&one); err != nil {
		return fmt.Errorf("ping database: %w", err)
	}
	return nil
}
