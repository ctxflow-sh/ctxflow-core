// Package db is a stub of the data layer.
package db

import (
	"context"

	"github.com/go-jet/jet/v2/postgres"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Handle is a stub.
type Handle interface{ h() }

// TenantTx is a stub.
type TenantTx struct{}

func (TenantTx) h() {}

// Pool is a stub.
type Pool struct{}

// Queryer is a stub.
type Queryer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Q is a stub.
func Q(Handle) Queryer { return nil }

// Collect is a stub.
func Collect[T any](ctx context.Context, h Handle, stmt postgres.SelectStatement) ([]T, error) {
	return nil, nil
}

// WithTenantSwitch is a stub.
func WithTenantSwitch(ctx context.Context, p *Pool, fn func()) error { return nil }

// WithTenant is a stub.
func WithTenant(ctx context.Context, p *Pool, fn func(TenantTx)) error { return nil }

// Open is a stub.
func Open() *Pool { return nil }
