package db

import (
	"context"
	"fmt"

	"github.com/go-jet/jet/v2/postgres"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Queryer runs statements: a pgx transaction, or the pool (autocommit). It is the DBTX interface that the output of
// sqlc (pgx/v5) expects; Q returns it.
type Queryer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Q is the only entry point to SQL: repo files and sqlc output call it, nobody else (the layer analyzer enforces it). The
// methods of the returned Queryer are for sqlc output (*_sqlc.go) only: a repo file passes db.Q(tx) to the generated
// New and never writes a SQL string itself.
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

// Collect runs a go-jet SELECT and maps every row to T by column name (`db` tags; alias every projection, for example
// table.Project.ID.AS("id")). It is the way to run dynamic SQL; static SQL goes through sqlc and Q. The parameter is
// jet's own SelectStatement, whose unexported methods seal it: a type with only an Sql() method does not compile.
// Jet's Raw* functions (RawStatement, Raw, RawString...) are banned (the layer analyzer enforces it), because they
// let free text into a query, which no type can prevent. The rows must be read to the end: an unclosed Rows makes the commit
// of the transaction fail with "conn busy" (Collect always closes them).
func Collect[T any](ctx context.Context, h Handle, stmt postgres.SelectStatement) ([]T, error) {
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

// CollectOne is Collect for a statement that must return exactly one row; ErrNoRows when there is none.
func CollectOne[T any](ctx context.Context, h Handle, stmt postgres.SelectStatement) (T, error) {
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
