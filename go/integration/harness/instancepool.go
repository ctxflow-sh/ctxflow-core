package harness

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Pool opens a pool of the superuser on the copy, closed when the test ends. Use it with RowsOn and OneOn to seed and
// read the rows of the instance.
func (e EmptyInstance) Pool(t testing.TB) *pgxpool.Pool {
	t.Helper()
	pool, err := pgxpool.New(context.Background(), e.AdminURL)
	if err != nil {
		t.Fatalf("connect to the empty instance: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// ExecOn runs a statement as the superuser on another database (see EmptyInstance.Pool).
func ExecOn(t testing.TB, db *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := db.Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("exec %q: %v", sql, err)
	}
}
