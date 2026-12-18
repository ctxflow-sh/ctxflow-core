package db

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// ErrClosed is returned by every use of a handle after its transaction (or savepoint) ended.
var ErrClosed = errors.New("db: transaction is closed")

// ErrScopeChanged means the tenant setting of the transaction was altered by SQL run inside it.
var ErrScopeChanged = errors.New("db: app.tenant_id changed inside the transaction")

// rollbackTimeout bounds the rollback of a transaction whose context is already canceled.
const rollbackTimeout = 5 * time.Second

// executor is what runs statements: a pgx transaction, or the pool (autocommit).
type executor interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// scope is the state shared by a handle and the DBTX derived from it. pgx types live only here, in package db.
type scope struct {
	x         executor
	tx        pgx.Tx // nil for the autocommit handle
	tenantID  string
	projectID string
	done      atomic.Bool
}

// Handle is a transaction handle: TenantTx or Unscoped. The interface is sealed; Q and Collect take it.
type Handle interface {
	scope() *scope
}

// TenantTx is the transaction of one use case with the tenant settings active (app.tenant_id, and app.project_id
// when the use case has a project), so the row-level security policies apply. It is a value with no exported
// fields and no query methods: services pass it around and open savepoints, but only Q (repo files and generated
// code) turns it into something that runs SQL. It stops working when its function returns.
type TenantTx struct {
	s *scope
}

func (t TenantTx) scope() *scope { return t.s }

// TenantID is the tenant this transaction is scoped to.
func (t TenantTx) TenantID() string { return t.s.tenantID }

// ProjectID is the project the transaction is scoped to ("" when none).
func (t TenantTx) ProjectID() string { return t.s.projectID }

// Options of a tenant transaction.
type Options struct {
	// ProjectID sets app.project_id too (tables whose policy also filters by project).
	ProjectID string
	// Snapshot runs a read-only REPEATABLE READ transaction: one consistent view for many reads.
	Snapshot bool
	// VerifyScope re-reads app.tenant_id just before COMMIT and fails (rollback) if SQL changed it. It costs one
	// round trip. It catches accidents only: a statement that sets another tenant and sets this one back passes.
	VerifyScope bool
}

func (p *Pool) begin(ctx context.Context, snapshot bool) (pgx.Tx, error) {
	var o pgx.TxOptions
	if snapshot {
		o = pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}
	}
	tx, err := p.p.BeginTx(ctx, o)
	if err != nil {
		return nil, fmt.Errorf("db: begin: %w", err)
	}
	return tx, nil
}

// run executes setup and fn on tx, then ends tx: commit when both succeed, rollback on an error or a panic.
// h is the handle given to fn; s is its scope.
func run[H Handle](ctx context.Context, tx pgx.Tx, h H, setup func(context.Context) error, verify bool, fn func(context.Context, H) error) (err error) {
	s := h.scope()
	defer func() {
		s.done.Store(true)
		if r := recover(); r != nil {
			rollback(ctx, tx)
			panic(r)
		}
		if err != nil {
			rollback(ctx, tx)
		}
	}()
	if setup != nil {
		if err = setup(ctx); err != nil {
			return err
		}
	}
	if err = fn(ctx, h); err != nil {
		return err
	}
	if verify {
		if err = verifyTenant(ctx, tx, s.tenantID); err != nil {
			return err
		}
	}
	s.done.Store(true)
	if err = tx.Commit(ctx); err != nil {
		return fmt.Errorf("db: commit: %w", err)
	}
	return nil
}

func verifyTenant(ctx context.Context, tx pgx.Tx, tenantID string) error {
	var same bool
	if err := tx.QueryRow(ctx, `select current_setting('app.tenant_id', true) = $1`, tenantID).Scan(&same); err != nil {
		return fmt.Errorf("db: verify scope: %w", err)
	}
	if !same {
		return ErrScopeChanged
	}
	return nil
}

// rollback ends tx even when ctx is already canceled.
func rollback(ctx context.Context, tx pgx.Tx) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), rollbackTimeout)
	defer cancel()
	_ = tx.Rollback(ctx) // the transaction may be ended already; the connection is discarded if it is not usable
}

// setTenant sets app.tenant_id, and app.project_id when projectID is not empty, transaction-local, in one statement.
func setTenant(ctx context.Context, tx pgx.Tx, tenantID, projectID string) error {
	var err error
	if projectID == "" {
		_, err = tx.Exec(ctx, `select set_config('app.tenant_id', $1, true)`, tenantID)
	} else {
		_, err = tx.Exec(ctx, `select set_config('app.tenant_id', $1, true), set_config('app.project_id', $2, true)`, tenantID, projectID)
	}
	if err != nil {
		return fmt.Errorf("db: set tenant: %w", err)
	}
	return nil
}

// WithTenant runs fn in a transaction where app.tenant_id (and app.project_id when Options.ProjectID is given) are
// set with transaction-local set_config, so the row-level security policies apply. fn returning nil commits; an
// error or a panic rolls back. The settings are transaction-local, so they cannot leak to the next client of a
// pooled connection. It is the only way to touch tenant tables.
func WithTenant(ctx context.Context, p *Pool, tenantID string, o Options, fn func(ctx context.Context, tx TenantTx) error) error {
	if tenantID == "" {
		return errors.New("db: empty tenantID")
	}
	tx, err := p.begin(ctx, o.Snapshot)
	if err != nil {
		return err
	}
	h := TenantTx{s: &scope{x: tx, tx: tx, tenantID: tenantID, projectID: o.ProjectID}}
	setup := func(ctx context.Context) error { return setTenant(ctx, tx, tenantID, o.ProjectID) }
	return run(ctx, tx, h, setup, o.VerifyScope, fn)
}

// WithTenantSwitch opens one transaction with no tenant set, where enter(tenantID) sets app.tenant_id for the
// statements that follow. It exists for the one use case that works on several tenants atomically (the account
// delete); everything else uses WithTenant. Only that use case may import it (the layer analyzer enforces it).
func WithTenantSwitch(ctx context.Context, p *Pool, fn func(ctx context.Context, tx TenantTx, enter func(ctx context.Context, tenantID string) error) error) error {
	tx, err := p.begin(ctx, false)
	if err != nil {
		return err
	}
	h := TenantTx{s: &scope{x: tx, tx: tx}}
	enter := func(ctx context.Context, tenantID string) error {
		if tenantID == "" {
			return errors.New("db: empty tenantID")
		}
		if h.s.done.Load() {
			return ErrClosed
		}
		if err := setTenant(ctx, tx, tenantID, ""); err != nil {
			return err
		}
		h.s.tenantID, h.s.projectID = tenantID, ""
		return nil
	}
	return run(ctx, tx, h, nil, false, func(ctx context.Context, h TenantTx) error { return fn(ctx, h, enter) })
}

// Savepoint runs fn in a nested transaction (a savepoint) of t, with its own TenantTx. fn returning nil releases
// the savepoint; an error or a panic rolls back to it and the error is returned, leaving t usable.
func (t TenantTx) Savepoint(ctx context.Context, fn func(ctx context.Context, tx TenantTx) error) error {
	if t.s.done.Load() {
		return ErrClosed
	}
	sp, err := t.s.tx.Begin(ctx)
	if err != nil {
		return fmt.Errorf("db: savepoint: %w", err)
	}
	h := TenantTx{s: &scope{x: sp, tx: sp, tenantID: t.s.tenantID, projectID: t.s.projectID}}
	return run(ctx, sp, h, nil, false, fn)
}

// InProject narrows the transaction to a project (app.project_id), for a repo that needs a project the
// transaction did not start with.
func (t TenantTx) InProject(ctx context.Context, projectID string) error {
	if projectID == "" {
		return errors.New("db: empty projectID")
	}
	if t.s.done.Load() {
		return ErrClosed
	}
	if _, err := t.s.tx.Exec(ctx, `select set_config('app.project_id', $1, true)`, projectID); err != nil {
		return fmt.Errorf("db: set project: %w", err)
	}
	t.s.projectID = projectID
	return nil
}

// Unscoped is a handle with no tenant: for tables without row-level security (instance, licensing, sessions) and
// for calls to SECURITY DEFINER functions. It is either one autocommit statement at a time (Pool.Unscoped) or one
// transaction (WithoutTenant). A tenant table read through it shows no rows and refuses writes, because the
// policies see no app.tenant_id.
type Unscoped struct {
	s *scope
}

func (u Unscoped) scope() *scope { return u.s }

// Unscoped returns the autocommit handle: every statement runs by itself on a pooled connection.
func (p *Pool) Unscoped() Unscoped {
	return Unscoped{s: &scope{x: p.p}}
}

// WithoutTenant runs fn in one transaction with no tenant set. fn returning nil commits; an error or a panic rolls
// back. Snapshot makes it a read-only REPEATABLE READ transaction.
func WithoutTenant(ctx context.Context, p *Pool, snapshot bool, fn func(ctx context.Context, tx Unscoped) error) error {
	tx, err := p.begin(ctx, snapshot)
	if err != nil {
		return err
	}
	return run(ctx, tx, Unscoped{s: &scope{x: tx, tx: tx}}, nil, false, fn)
}
