//go:build integration

package integration

import (
	"context"
	"reflect"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Admin is the shared pool of the superuser: it seeds and reads data bypassing RLS.
func Admin() *pgxpool.Pool { return adminPool }

// Exec runs a statement as the superuser ($1, $2... are the arguments) and fails the test on error.
func Exec(t testing.TB, sql string, args ...any) {
	t.Helper()
	if _, err := adminPool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("exec %q: %v", sql, err)
	}
}

// Rows runs a query as the superuser and scans every row into a T. T is a struct whose `db` tags name the
// columns, or a scalar for a one-column query.
func Rows[T any](t testing.TB, sql string, args ...any) []T {
	t.Helper()
	rows, err := adminPool.Query(context.Background(), sql, args...)
	if err != nil {
		t.Fatalf("query %q: %v", sql, err)
	}
	var out []T
	if reflect.TypeFor[T]().Kind() == reflect.Struct {
		out, err = pgx.CollectRows(rows, pgx.RowToStructByName[T])
	} else {
		out, err = pgx.CollectRows(rows, pgx.RowTo[T])
	}
	if err != nil {
		t.Fatalf("scan %q: %v", sql, err)
	}
	return out
}

// One is Rows for a query that must return exactly one row.
func One[T any](t testing.TB, sql string, args ...any) T {
	t.Helper()
	rows := Rows[T](t, sql, args...)
	if len(rows) != 1 {
		t.Fatalf("query %q: want 1 row, got %d", sql, len(rows))
	}
	return rows[0]
}
