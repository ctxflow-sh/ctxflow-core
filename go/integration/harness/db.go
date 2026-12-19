package harness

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
	return RowsOn[T](t, adminPool, sql, args...)
}

// RowsOn is Rows on another database (see EmptyInstance.Pool).
func RowsOn[T any](t testing.TB, db *pgxpool.Pool, sql string, args ...any) []T {
	t.Helper()
	rows, err := db.Query(context.Background(), sql, args...)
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
	return OneOn[T](t, adminPool, sql, args...)
}

// OneOn is One on another database (see EmptyInstance.Pool).
func OneOn[T any](t testing.TB, db *pgxpool.Pool, sql string, args ...any) T {
	t.Helper()
	rows := RowsOn[T](t, db, sql, args...)
	if len(rows) != 1 {
		t.Fatalf("query %q: want 1 row, got %d", sql, len(rows))
	}
	return rows[0]
}

// UseDatabase makes Exec, Rows, One and every seeding helper work on the database of adminURL (for example the AdminURL
// of a NewEmptyInstance) until the test ends. The redirect is global: do not use it in parallel tests.
func UseDatabase(t testing.TB, adminURL string) {
	t.Helper()
	pool, err := pgxpool.New(context.Background(), adminURL)
	if err != nil {
		t.Fatalf("connect %s: %v", adminURL, err)
	}
	previous := adminPool
	adminPool = pool
	t.Cleanup(func() {
		adminPool = previous
		pool.Close()
	})
}
