package db

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Queryer is what the DBTX interface of sqlc's pgx/v5 output expects. Q returns it; nothing else in the module implements it.
type Queryer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Q is the one door to SQL: repo files and sqlc output call it, nobody else (the layer analyzer enforces it).
// It returns an unexported wrapper: a type assertion to pgx.Tx or pgx.Conn fails, and Rows.Conn() is nil.
// Typical use in a repo file: New(db.Q(tx)).ListProjects(ctx).
func Q(h Handle) Queryer { return scoped{h.scope()} }

type scoped struct{ s *scope }

func (q scoped) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	if q.s.done.Load() {
		return pgconn.CommandTag{}, ErrClosed
	}
	return q.s.x.Exec(ctx, sql, args...)
}

func (q scoped) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	if q.s.done.Load() {
		return nil, ErrClosed
	}
	rows, err := q.s.x.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	return noConnRows{rows}, nil
}

func (q scoped) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	if q.s.done.Load() {
		return errRow{ErrClosed}
	}
	return q.s.x.QueryRow(ctx, sql, args...)
}

// noConnRows hides the *pgx.Conn that pgx.Rows would hand out.
type noConnRows struct{ pgx.Rows }

func (noConnRows) Conn() *pgx.Conn { return nil }

type errRow struct{ err error }

func (r errRow) Scan(...any) error { return r.err }

// Statement is a built query: text plus arguments. Query builders (go-jet) satisfy it; a plain string does not, so
// hand-written SQL cannot reach Collect.
type Statement interface {
	Sql() (query string, args []any)
}

// Collect runs a built statement and maps every row to T by column name (`db` tags). It is the door for dynamic SQL
// built with go-jet; static SQL goes through sqlc and Q.
func Collect[T any](ctx context.Context, h Handle, stmt Statement) ([]T, error) {
	query, args := stmt.Sql()
	rows, err := Q(h).Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("db: query: %w", err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByName[T])
	if err != nil {
		return nil, fmt.Errorf("db: collect rows: %w", err)
	}
	return out, nil
}

// CollectOne is Collect for a statement that must return exactly one row; pgx.ErrNoRows when there is none.
func CollectOne[T any](ctx context.Context, h Handle, stmt Statement) (T, error) {
	query, args := stmt.Sql()
	rows, err := Q(h).Query(ctx, query, args...)
	if err != nil {
		var zero T
		return zero, fmt.Errorf("db: query: %w", err)
	}
	out, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByName[T])
	if err != nil {
		return out, fmt.Errorf("db: collect row: %w", err)
	}
	return out, nil
}
