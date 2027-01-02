//go:build integration

package sso

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// lastMigrationBefore is the migration of the single sign-on configuration; the unique constraints come after it.
const lastMigrationBefore = 29

var uniqueAccount = regexp.MustCompile(`(?is)unique.*\baccount\b|\baccount\b.*unique`)

// constraintVersion is the first migration after lastMigrationBefore that makes accounts unique.
func constraintVersion(t *testing.T) int {
	t.Helper()
	files, err := filepath.Glob("../../migrations/*.sql")
	if err != nil {
		t.Fatalf("migrations: %v", err)
	}
	for _, file := range files {
		number, _, _ := strings.Cut(filepath.Base(file), "_")
		version, err := strconv.Atoi(number)
		if err != nil || version <= lastMigrationBefore {
			continue
		}
		data, err := os.ReadFile(filepath.Clean(file))
		if err != nil {
			t.Fatalf("migration: %v", err)
		}
		up, _, _ := strings.Cut(string(data), "-- +goose Down")
		if uniqueAccount.MatchString(up) {
			return version
		}
	}
	t.Fatalf("no migration after %d makes (provider_id, account_id) of account unique", lastMigrationBefore)
	return 0
}

// uniqueIndexes are the full (not partial) unique indexes of a table on exactly the columns, in any order.
func uniqueIndexes(t *testing.T, db *pgxpool.Pool, table string, columns ...string) []string {
	t.Helper()
	return harness.RowsOn[string](t, db, `select i.indexrelid::regclass::text from pg_index i
		where i.indrelid = ('public.' || quote_ident($1))::regclass and i.indisunique and i.indpred is null and i.indisvalid
		and (select array_agg(a.attname::text order by a.attname) from pg_attribute a
			where a.attrelid = i.indrelid and a.attnum = any(i.indkey::int2[])) = (select array_agg(c order by c) from unnest($2::text[]) c)`,
		table, columns)
}

// dropUnique removes a unique index, with the constraint it belongs to when it has one.
func dropUnique(t *testing.T, db *pgxpool.Pool, table, index string) {
	t.Helper()
	constraints := harness.RowsOn[string](t, db, `select conname::text from pg_constraint where conindid = $1::regclass`, index)
	if len(constraints) == 0 {
		harness.ExecOn(t, db, `drop index `+index)
		return
	}
	harness.ExecOn(t, db, `alter table `+pgx.Identifier{table}.Sanitize()+` drop constraint `+pgx.Identifier{constraints[0]}.Sanitize())
}

// uniqueColumns are the columns each table is unique on.
var uniqueColumns = map[string][]string{"account": {"provider_id", "account_id"}, "member": {"organization_id", "user_id"}}

// uniqueCase is a table that must be unique on columns.
type uniqueCase struct {
	table string
	// insert adds one row of the duplicated pair for the user $2 of the organization $3; $1 is the id of the row.
	insert string
}

// AC9: the unique constraints are in place, and duplicates in existing data stop the migration without losing a row.
func TestSignInMigration(t *testing.T) {
	version := constraintVersion(t)
	for _, tc := range []uniqueCase{
		{"account", `insert into account (id, provider_id, account_id, user_id, updated_at)
			select $1, 'sso:it', 'same-subject', $2, now() where $3::text is not null`},
		{"member", `insert into member (id, user_id, organization_id, role, created_at)
			values ($1, $2, $3, 'member', now())`},
	} {
		t.Run("AC9 "+tc.table, func(t *testing.T) { assertUnique(t, version, tc) })
	}
}

func assertUnique(t *testing.T, version int, tc uniqueCase) {
	t.Helper()
	instance := harness.NewEmptyInstance(t)
	db := instance.Pool(t)
	if len(uniqueIndexes(t, db, tc.table, uniqueColumns[tc.table]...)) == 0 {
		t.Fatalf("%s has no unique constraint on %v", tc.table, uniqueColumns[tc.table])
	}
	tenant := harness.SeedTenantOn(t, db, "sso-migration")
	userID := "usr-" + uuid.NewString()
	harness.ExecOn(t, db, `insert into "user" (id, name, email, email_verified) values ($1, 'it', $1 || '@example.test', true)`, userID)
	add := func() error {
		_, err := db.Exec(context.Background(), tc.insert, uuid.NewString(), userID, tenant.TenantID)
		return err
	}
	if err := add(); err != nil {
		t.Fatalf("first row: %v", err)
	}
	harness.Equal(t, "SQLSTATE of a second row", harness.PgCode(add()), "23505")

	// SQL: the database as it was before the constraints, with a duplicate.
	// Both tables lose theirs: the migration creates the two again.
	for table, columns := range uniqueColumns {
		for _, index := range uniqueIndexes(t, db, table, columns...) {
			dropUnique(t, db, table, index)
		}
	}
	harness.ExecOn(t, db, `delete from goose_db_version where version_id >= $1`, version)
	if err := add(); err != nil {
		t.Fatalf("duplicate row: %v", err)
	}
	rows := func() []string {
		return harness.RowsOn[string](t, db, `select x::text from `+pgx.Identifier{tc.table}.Sanitize()+` x order by 1`)
	}
	before := rows()

	result := instance.Migrate(t)
	output := strings.ToLower(result.Stdout + result.Stderr)
	if result.ExitCode == 0 {
		t.Fatalf("the migration succeeded over duplicates:\n%s", output)
	}
	// The message names the table and says that its rows are not unique.
	_, failure, _ := strings.Cut(output, `"level":"error"`)
	if !strings.Contains(failure, tc.table) || (!strings.Contains(failure, "duplicate") && !strings.Contains(failure, "unique")) {
		t.Errorf("the failure does not say that %s holds duplicates:\n%s", tc.table, output)
	}
	harness.Equal(t, "rows after the failed migration", rows(), before)
	harness.Equal(t, "constraint after the failed migration", len(uniqueIndexes(t, db, tc.table, uniqueColumns[tc.table]...)), 0)
}
