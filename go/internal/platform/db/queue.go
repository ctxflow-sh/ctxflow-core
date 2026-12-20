package db

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
)

// This file lets a library that speaks database/sql (the job queue, gue) and the tenant handles of this package work
// in ONE transaction. The pool has a database/sql view (Pool.SQL) whose connections come from the same pgx pool. A
// transaction that begins with a Capture in its context is begun by pgx, not by the stdlib adapter, and the Capture
// keeps the pgx.Tx: the library sees a *sql.Tx, the use case sees TenantTx or Unscoped handles, and both are the same
// server transaction, committed or rolled back together by whoever ends the *sql.Tx.

// Capture is the pgx transaction behind a database/sql transaction that was begun with its context (Pool.Capture).
type Capture struct {
	p     *Pool
	tx    pgx.Tx
	sqlTx *sql.Tx
}

type captureKey struct{}

// ErrNoCapturedTx means a Capture was used before a transaction began with its context.
var ErrNoCapturedTx = errors.New("db: no transaction was begun with this capture")

// Capture returns a context that makes the next transaction begun through Pool.SQL with it a captured one, and the
// Capture that gives handles on that transaction. Use one Capture per transaction.
func (p *Pool) Capture(ctx context.Context) (context.Context, *Capture) {
	c := &Capture{p: p}
	return context.WithValue(ctx, captureKey{}, c), c
}

// CaptureOf returns the Capture of ctx, nil when ctx has none.
func CaptureOf(ctx context.Context) *Capture {
	c, _ := ctx.Value(captureKey{}).(*Capture)
	return c
}

// SQL returns the database/sql view of the pool, for libraries that need one. It keeps no idle connection: a
// connection goes back to the pool when its statement or transaction ends, so an idle process holds none.
func (p *Pool) SQL() *sql.DB {
	p.sqlOnce.Do(func() {
		p.sql = sql.OpenDB(bridgeConnector{inner: stdlib.GetPoolConnector(p.p)})
		p.sql.SetMaxIdleConns(0)
	})
	return p.sql
}

// WithSQLTx begins a transaction through database/sql, hands its Capture to fn and commits when fn returns nil (an error
// or a panic rolls back). fn reaches the *sql.Tx with Capture.SQLTx and the tenant handles with the other methods of
// Capture.
func (p *Pool) WithSQLTx(ctx context.Context, fn func(ctx context.Context, c *Capture) error) (err error) {
	ctx, c := p.Capture(ctx)
	tx, err := p.SQL().BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("db: begin: %w", err)
	}
	c.sqlTx = tx
	defer func() {
		if r := recover(); r != nil {
			_ = tx.Rollback()
			panic(r)
		}
	}()
	if err := fn(ctx, c); err != nil {
		_ = tx.Rollback()
		return limitError(err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("db: commit: %w", err)
	}
	return nil
}

// SQLTx is the database/sql transaction of a Capture begun by WithSQLTx (nil for a transaction the library began).
func (c *Capture) SQLTx() *sql.Tx { return c.sqlTx }

// open starts a savepoint on the captured transaction.
func (c *Capture) open(ctx context.Context) (pgx.Tx, error) {
	if c.tx == nil {
		return nil, ErrNoCapturedTx
	}
	sp, err := c.tx.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("db: savepoint: %w", err)
	}
	return sp, nil
}

// WithoutTenant is the package-level WithoutTenant on the captured transaction: fn runs in a savepoint with an empty
// tenant and project. An error rolls back to the savepoint and leaves the transaction usable; the caller ends it.
func (c *Capture) WithoutTenant(ctx context.Context, fn func(ctx context.Context, tx Unscoped) error) error {
	sp, err := c.open(ctx)
	if err != nil {
		return err
	}
	setup := func(ctx context.Context) error { return setTenant(ctx, sp, "", "", c.p.requestTimeout(ctx)) }
	return run(ctx, sp, Unscoped{s: &scope{x: sp, tx: sp}}, setup, noVerify, fn)
}

// tenantHandle opens a savepoint and the handle of a tenant on it.
func (c *Capture) tenantHandle(ctx context.Context, tenantID string) (pgx.Tx, TenantTx, error) {
	if tenantID == "" {
		return nil, TenantTx{}, errors.New("db: empty tenantID")
	}
	sp, err := c.open(ctx)
	if err != nil {
		return nil, TenantTx{}, err
	}
	return sp, TenantTx{s: &scope{x: sp, tx: sp, tenantID: tenantID}}, nil
}

// WithTenant is the package-level WithTenant on the captured transaction (no project).
func (c *Capture) WithTenant(ctx context.Context, tenantID string, fn func(ctx context.Context, tx TenantTx) error) error {
	sp, h, err := c.tenantHandle(ctx, tenantID)
	if err != nil {
		return err
	}
	setup := func(ctx context.Context) error { return setTenant(ctx, sp, tenantID, "", c.p.requestTimeout(ctx)) }
	return run(ctx, sp, h, setup, noVerify, fn)
}

// WithEnvironment is the package-level WithEnvironment on the captured transaction. A missing environment is a
// NOT_FOUND error before fn runs.
func (c *Capture) WithEnvironment(ctx context.Context, tenantID, environmentID string, fn func(ctx context.Context, tx TenantTx, env Environment) error) error {
	sp, h, err := c.tenantHandle(ctx, tenantID)
	if err != nil {
		return err
	}
	var env Environment
	setup := func(ctx context.Context) error {
		var err error
		env, err = lookupEnvironment(ctx, sp, tenantID, "", environmentID, c.p.requestTimeout(ctx))
		h.s.projectID = env.ProjectID
		return err
	}
	return run(ctx, sp, h, setup, noVerify, func(ctx context.Context, tx TenantTx) error { return fn(ctx, tx, env) })
}

// Savepoint runs fn in a nested transaction (a savepoint) of u, like TenantTx.Savepoint.
func (u Unscoped) Savepoint(ctx context.Context, fn func(ctx context.Context, tx Unscoped) error) error {
	if u.s.done.Load() {
		return ErrClosed
	}
	sp, err := u.s.tx.Begin(ctx)
	if err != nil {
		return fmt.Errorf("db: savepoint: %w", err)
	}
	return run(ctx, sp, Unscoped{s: &scope{x: sp, tx: sp}}, nil, noVerify, fn)
}

// bridgeConnector gives database/sql the pool connections of the pgx stdlib adapter, with the transaction of a Capture.
type bridgeConnector struct{ inner driver.Connector }

func (b bridgeConnector) Connect(ctx context.Context) (driver.Conn, error) {
	dc, err := b.inner.Connect(ctx)
	if err != nil {
		return nil, err
	}
	c, ok := dc.(*stdlib.Conn)
	if !ok {
		_ = dc.Close()
		return nil, errors.New("db: unexpected driver connection")
	}
	return &bridgeConn{Conn: c}, nil
}

func (b bridgeConnector) Driver() driver.Driver { return b.inner.Driver() }

// bridgeConn is the stdlib connection; only BeginTx differs.
type bridgeConn struct{ *stdlib.Conn }

func (c *bridgeConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	capture := CaptureOf(ctx)
	if capture == nil {
		return c.Conn.BeginTx(ctx, opts)
	}
	if c.Conn.Conn().IsClosed() {
		return nil, driver.ErrBadConn
	}
	if sql.IsolationLevel(opts.Isolation) != sql.LevelDefault || opts.ReadOnly {
		return nil, errors.New("db: a captured transaction takes the default options")
	}
	tx, err := c.Conn.Conn().Begin(ctx)
	if err != nil {
		return nil, err
	}
	capture.tx = tx
	return capturedTx{ctx: ctx, tx: tx}, nil
}

type capturedTx struct {
	ctx context.Context
	tx  pgx.Tx
}

func (t capturedTx) Commit() error   { return t.tx.Commit(t.ctx) }
func (t capturedTx) Rollback() error { return t.tx.Rollback(t.ctx) }

// closeSQL closes the database/sql view when it was opened.
func (p *Pool) closeSQL() {
	if p.sql != nil {
		_ = p.sql.Close()
	}
}
