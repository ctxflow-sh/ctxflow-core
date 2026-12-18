package db

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/domainerr"
)

// Caller is the tenant a request belongs to and, for a key limited to one project, that project.
type Caller struct {
	TenantID string
	// ProjectID limits the caller to one project; empty means every project of the tenant.
	ProjectID string
}

// Environment is the chain a read of one environment runs in.
type Environment struct {
	TenantID      string
	ProjectID     string
	EnvironmentID string
}

// EnvironmentOptions of WithEnvironment.
type EnvironmentOptions struct {
	// Snapshot runs a read-only REPEATABLE READ transaction.
	Snapshot bool
}

// WithEnvironment is WithTenant for a read of one environment of the caller's tenant: in one transaction it finds
// the project of the environment, sets app.project_id to it and runs fn. It returns a domainerr NOT_FOUND when the
// tenant has no such environment, and the same for a caller limited to another project, so an environment of
// another tenant is never told apart from one that does not exist. The tenant setting and the lookup travel in one
// round trip.
func WithEnvironment(ctx context.Context, p *Pool, c Caller, environmentID string, o EnvironmentOptions, fn func(ctx context.Context, tx TenantTx, env Environment) error) error {
	if c.TenantID == "" {
		return errors.New("db: empty tenantID")
	}
	tx, err := p.begin(ctx, o.Snapshot)
	if err != nil {
		return err
	}
	h := TenantTx{s: &scope{x: tx, tx: tx, tenantID: c.TenantID}}
	var env Environment
	setup := func(ctx context.Context) error {
		var err error
		env, err = lookupEnvironment(ctx, tx, c, environmentID)
		h.s.projectID = env.ProjectID
		return err
	}
	return run(ctx, tx, h, setup, false, func(ctx context.Context, tx TenantTx) error { return fn(ctx, tx, env) })
}

const lookupEnvironmentSQL = `select project_id, set_config('app.project_id', project_id, true)
from environment
where tenant_id = $1 and id = $2 and ($3::text is null or project_id = $3)`

// lookupEnvironment sets the tenant, then reads the environment and sets its project, in one batch.
func lookupEnvironment(ctx context.Context, tx pgx.Tx, c Caller, environmentID string) (Environment, error) {
	var only *string
	if c.ProjectID != "" {
		only = &c.ProjectID
	}
	var b pgx.Batch
	b.Queue(`select set_config('app.tenant_id', $1, true)`, c.TenantID)
	b.Queue(lookupEnvironmentSQL, c.TenantID, environmentID, only)
	br := tx.SendBatch(ctx, &b)
	if _, err := br.Exec(); err != nil {
		_ = br.Close() // the failure of the first statement is the one to report
		return Environment{}, fmt.Errorf("db: set tenant: %w", err)
	}
	var projectID, applied string
	err := br.QueryRow().Scan(&projectID, &applied)
	if closeErr := br.Close(); err == nil {
		err = closeErr
	}
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return Environment{}, domainerr.NotFound("Environment not found")
	case err != nil:
		return Environment{}, fmt.Errorf("db: find environment: %w", err)
	}
	return Environment{TenantID: c.TenantID, ProjectID: projectID, EnvironmentID: environmentID}, nil
}
