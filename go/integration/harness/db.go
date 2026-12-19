package harness

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Exec runs a statement as the superuser ($1, $2... are the arguments) and fails the test on error.
func Exec(t testing.TB, sql string, args ...any) {
	t.Helper()
	if _, err := adminPool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("exec %q: %v", sql, err)
	}
}

// ExecWithoutTriggers runs a statement as the superuser on a connection with the triggers off
// (session_replication_role = replica): the append-only triggers of the ledger also stop the superuser, so a test that
// needs a state the API cannot reach (a tampered chain) uses this.
func ExecWithoutTriggers(t testing.TB, sql string, args ...any) {
	t.Helper()
	ctx := context.Background()
	cfg, err := pgx.ParseConfig(AdminURL)
	if err != nil {
		t.Fatalf("admin URL: %v", err)
	}
	cfg.RuntimeParams["session_replication_role"] = "replica"
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		t.Fatalf("connect without triggers: %v", err)
	}
	defer func() { _ = conn.Close(ctx) }()
	if _, err := conn.Exec(ctx, sql, args...); err != nil {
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

// Count runs a query that selects one number (select count(*)::int ...) as the superuser and returns it.
func Count(t testing.TB, sql string, args ...any) int {
	t.Helper()
	return One[int](t, sql, args...)
}

// RowsWhere counts, for every table of the public schema that has the column, the rows whose column is value. The tables in
// skip are left out (the audit outlives what it describes, so a purge test leaves it out).
func RowsWhere(t testing.TB, column, value string, skip ...string) map[string]int {
	t.Helper()
	if skip == nil {
		skip = []string{}
	}
	counts := map[string]int{}
	for _, table := range Rows[string](t, `select c.table_name from information_schema.columns c
		join information_schema.tables t on t.table_schema = c.table_schema and t.table_name = c.table_name and t.table_type = 'BASE TABLE'
		where c.table_schema = 'public' and c.column_name = $1 and not c.table_name = any($2) order by c.table_name`, column, skip) {
		counts[table] = Count(t, `select count(*)::int from `+pgx.Identifier{table}.Sanitize()+` where `+pgx.Identifier{column}.Sanitize()+` = $1`, value)
	}
	return counts
}

// TablesMentioning lists the tables of the public schema that hold a row whose text form contains needle: the scan an
// erasure must leave empty. The needle is matched as plain text (no wildcard).
func TablesMentioning(t testing.TB, needle string) []string {
	t.Helper()
	var hits []string
	for _, table := range Rows[string](t, `select table_name from information_schema.tables
		where table_schema = 'public' and table_type = 'BASE TABLE' order by 1`) {
		if Count(t, `select count(*)::int from `+pgx.Identifier{table}.Sanitize()+` x where strpos(x::text, $1) > 0`, needle) > 0 {
			hits = append(hits, table)
		}
	}
	return hits
}

// HoldLock runs a statement that takes a row lock (select ... for update) as the superuser in a transaction that stays
// open until release is called or the test ends. Other connections that need the lock wait for it.
func HoldLock(t testing.TB, sql string, args ...any) (release func()) {
	t.Helper()
	ctx := context.Background()
	tx, err := adminPool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	if _, err := tx.Exec(ctx, sql, args...); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("lock %q: %v", sql, err)
	}
	var once sync.Once
	release = func() {
		once.Do(func() {
			if err := tx.Rollback(ctx); err != nil {
				t.Errorf("release the lock: %v", err)
			}
		})
	}
	t.Cleanup(release)
	return release
}

// AppTx runs fn in a transaction as the app role (ctxflow_app, subject to RLS) with the settings the server puts on a
// tenant transaction: app.tenant_id and, when projectID is not empty, app.project_id. It commits when fn returns nil
// and rolls back otherwise, and returns fn's error (or the one of the connection) so a test can check an SQLSTATE
// with PgCode.
func AppTx(t testing.TB, tenantID, projectID string, fn func(ctx context.Context, tx pgx.Tx) error) error {
	t.Helper()
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, appURL)
	if err != nil {
		t.Fatalf("connect as the app role: %v", err)
	}
	defer func() { _ = conn.Close(ctx) }()
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	settings := [][2]string{{"app.tenant_id", tenantID}, {"app.project_id", projectID}}
	for _, s := range settings {
		if s[1] == "" {
			continue
		}
		if _, err := tx.Exec(ctx, `select set_config($1, $2, true)`, s[0], s[1]); err != nil {
			t.Fatalf("set %s: %v", s[0], err)
		}
	}
	if err := fn(ctx, tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// AppExec runs one statement as the app role (see AppTx) and returns its error, nil when it succeeded. A statement that
// the role must not run returns the error the database gave.
func AppExec(t testing.TB, tenantID, projectID, sql string, args ...any) error {
	t.Helper()
	return AppTx(t, tenantID, projectID, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, sql, args...)
		return err
	})
}

// PgCode is the SQLSTATE of a Postgres error, or "" when err is none.
func PgCode(err error) string {
	if pg, ok := errors.AsType[*pgconn.PgError](err); ok {
		return pg.Code
	}
	return ""
}
