package db

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
)

// Environment is the chain a read of one environment runs in.
type Environment struct {
	TenantID      string
	ProjectID     string
	EnvironmentID string
	// Floor is the ledger retention floor: the start of the UTC day `ledger_retention_days` back, or nil when the
	// environment keeps everything. A read shows only what was received at or after it (see ReceivedFrom).
	Floor *time.Time
}

// noFloor is the lower bound of a read with no retention: before any receipt time.
var noFloor = time.Date(1970, 1, 1, 0, 0, 0, 0, time.UTC)

// ReceivedFrom is the bound a read puts on `received_at` (`received_at >= bound`): the retention floor, or the epoch
// when the environment keeps everything. Rows below the floor are hidden at read time, whether or not the ledger sweep
// has deleted them yet.
func (e Environment) ReceivedFrom() time.Time {
	if e.Floor == nil {
		return noFloor
	}
	return *e.Floor
}

// RaiseToFloor is from, or the floor when the floor is later: the start of a read window never goes below the floor.
func (e Environment) RaiseToFloor(from time.Time) time.Time {
	if e.Floor != nil && e.Floor.After(from) {
		return *e.Floor
	}
	return from
}

// EnvironmentOptions of WithEnvironment.
type EnvironmentOptions struct {
	// Snapshot runs a read-only REPEATABLE READ transaction.
	Snapshot bool
}

// WithEnvironment is WithTenant for a read of one environment of a tenant: in one transaction it finds the project of
// the environment, sets app.project_id to it and runs fn. limitProjectID is the project a limited caller (a service
// key) belongs to, or "" for none: the lookup then finds only environments of that project, and InProject inside fn
// refuses any other project. It returns a apierr NOT_FOUND when the tenant has no such environment, and the same
// for a caller limited to another project, so an environment of another tenant is never told apart from one that does
// not exist. The tenant setting and the lookup travel in one round trip.
//
// A transaction of WithEnvironment plans every statement with its own parameter values (plan_cache_mode =
// force_custom_plan, in the same round trip as the tenant). The readers of an environment take optional filters
// (`@x IS NULL OR col = @x`): Postgres may switch a prepared statement to a generic plan after a few runs, and a generic
// plan cannot narrow on a filter whose value it does not know (measured: 1.7 ms became 55 s in the statement-caching
// exec mode). Setting it here, and not per reader, means no reader can forget it.
func WithEnvironment(ctx context.Context, p *Pool, tenantID, limitProjectID, environmentID string, o EnvironmentOptions, fn func(ctx context.Context, tx TenantTx, env Environment) error) error {
	if tenantID == "" {
		return errors.New("db: empty tenantID")
	}
	tx, err := p.begin(ctx, o.Snapshot)
	if err != nil {
		return err
	}
	h := TenantTx{s: &scope{x: tx, tx: tx, tenantID: tenantID, limitProjectID: limitProjectID}}
	var env Environment
	setup := func(ctx context.Context) error {
		var err error
		env, err = lookupEnvironment(ctx, tx, tenantID, limitProjectID, environmentID, p.requestTimeout(ctx))
		h.s.projectID = env.ProjectID
		return err
	}
	return run(ctx, tx, h, setup, noVerify, func(ctx context.Context, tx TenantTx) error { return fn(ctx, tx, env) })
}

// The floor is the day boundary the ledger sweep cuts at: the UTC day `ledger_retention_days` days back.
const lookupEnvironmentSQL = `select project_id, set_config('app.project_id', project_id, true),
  case when ledger_retention_days is null then null
  else date_trunc('day', now() at time zone 'UTC' - make_interval(days => ledger_retention_days)) at time zone 'UTC' end
from environment
where tenant_id = $1 and id = $2 and ($3::text is null or project_id = $3)`

// lookupEnvironment sets the tenant, then reads the environment and sets its project, in one batch.
func lookupEnvironment(ctx context.Context, tx pgx.Tx, tenantID, limitProjectID, environmentID, timeout string) (Environment, error) {
	var only *string
	if limitProjectID != "" {
		only = &limitProjectID
	}
	var b pgx.Batch
	// An empty timeout keeps the statement_timeout of the server.
	var statementTimeout *string
	if timeout != "" {
		statementTimeout = &timeout
	}
	b.Queue(`select set_config('app.tenant_id', $1, true), set_config('app.project_id', '', true), set_config('plan_cache_mode', 'force_custom_plan', true), set_config('statement_timeout', coalesce($2, current_setting('statement_timeout')), true)`, tenantID, statementTimeout)
	b.Queue(lookupEnvironmentSQL, tenantID, environmentID, only)
	br := tx.SendBatch(ctx, &b)
	if _, err := br.Exec(); err != nil {
		_ = br.Close() // the failure of the first statement is the one to report
		return Environment{}, fmt.Errorf("db: set tenant: %w", err)
	}
	var projectID, applied string
	var floor *time.Time
	err := br.QueryRow().Scan(&projectID, &applied, &floor)
	if closeErr := br.Close(); err == nil {
		err = closeErr
	}
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return Environment{}, apierr.NewNotFound("Environment not found")
	case err != nil:
		return Environment{}, fmt.Errorf("db: find environment: %w", err)
	}
	return Environment{TenantID: tenantID, ProjectID: projectID, EnvironmentID: environmentID, Floor: floor}, nil
}
