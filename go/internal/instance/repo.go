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

// DBRole is the database role of the connection.
type DBRole struct {
	Name string
	// Privileged is true when the role skips row-level security: a superuser, or with BYPASSRLS.
	Privileged bool
	Superuser  bool
}

// IngestAgeSeconds is the age in seconds of the newest ledger event of the whole deployment, by the database clock;
// false when there is none.
func (r *Repo) IngestAgeSeconds(ctx context.Context) (age float64, found bool, err error) {
	err = db.WithoutTenant(ctx, r.pool, true, func(ctx context.Context, tx db.Unscoped) error {
		age, err = New(db.Q(tx)).IngestAgeSeconds(ctx)
		return err
	})
	if err != nil {
		return 0, false, fmt.Errorf("read ingest age: %w", err)
	}
	return age, age >= 0, nil
}

// NoUsersYet is true on a fresh instance: no user exists.
func (r *Repo) NoUsersYet(ctx context.Context) (none bool, err error) {
	err = db.WithoutTenant(ctx, r.pool, true, func(ctx context.Context, tx db.Unscoped) error {
		none, err = New(db.Q(tx)).NoUsersYet(ctx)
		return err
	})
	if err != nil {
		return false, fmt.Errorf("check users: %w", err)
	}
	return none, nil
}

// PendingRebuildChains counts the chains whose projection tag is not tag, up to limit.
func (r *Repo) PendingRebuildChains(ctx context.Context, tag string, limit int32) (n int32, err error) {
	err = db.WithoutTenant(ctx, r.pool, true, func(ctx context.Context, tx db.Unscoped) error {
		n, err = New(db.Q(tx)).CountPendingRebuildChains(ctx, CountPendingRebuildChainsParams{Tag: tag, MaxRows: limit})
		return err
	})
	if err != nil {
		return 0, fmt.Errorf("count pending rebuild chains: %w", err)
	}
	return n, nil
}

// CurrentRole is the database role of the connection.
func (r *Repo) CurrentRole(ctx context.Context) (role DBRole, err error) {
	err = db.WithoutTenant(ctx, r.pool, true, func(ctx context.Context, tx db.Unscoped) error {
		row, err := New(db.Q(tx)).CurrentRole(ctx)
		role = DBRole{Name: row.Name, Superuser: row.Superuser, Privileged: row.Superuser || row.BypassRls}
		return err
	})
	if err != nil {
		return DBRole{}, fmt.Errorf("read database role: %w", err)
	}
	return role, nil
}
