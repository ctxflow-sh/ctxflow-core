package main

import (
	"strings"
	"testing"
)

const sampleName = "00002_sample.sql"

const (
	noTx = "-- +goose NO TRANSACTION\n"
	ann  = "-- migration-check: allow destructive -- reason\n"
)

// ruleCase is one migration text and the number of problems the rules find in it (-1: only that there is one containing want).
type ruleCase struct {
	name string
	sql  string
	want int
}

func TestRules(t *testing.T) {
	cases := []ruleCase{
		// rule 1: concurrent index on big tables
		{"index without CONCURRENTLY on a quoted name", `CREATE INDEX a_idx ON "public"."span" (x);`, 1},
		{"unique index on span_text", "CREATE UNIQUE INDEX IF NOT EXISTS a ON ONLY span_text (x);", 1},
		{"index on evidence_event", "CREATE INDEX a ON evidence_event (x);", 1},
		{"index on end_user_trace", "CREATE INDEX a ON end_user_trace (x);", 1},
		{"index with CONCURRENTLY", noTx + "CREATE INDEX CONCURRENTLY a ON span (x);", 0},
		{"index on a small table", "CREATE INDEX a ON organization (x);", 0},
		{"index with an annotation", "-- migration-check: allow non-concurrent-index -- table is empty on every install\nCREATE INDEX a ON span (x);", 0},
		{"index on a table created in the same file", "CREATE TABLE \"span_extra\" (id int);\nCREATE INDEX a ON \"span_extra\" (id);", 0},
		{"doubled quote in an index name", `CREATE INDEX "a""b" ON "span" (x);`, 1},
		{"doubled quote index on a small table", `CREATE INDEX "a""b" ON "organization" (x);`, 0},
		{"CREATE TABLE IF NOT EXISTS does not exempt", "CREATE TABLE IF NOT EXISTS span_x (a int);\nCREATE INDEX i ON span_x (a);", 1},
		{"plain CREATE TABLE exempts", "CREATE TABLE span_x (a int);\nCREATE INDEX i ON span_x (a);", 0},
		// rule 1 for constraints that build an index
		{"ADD UNIQUE on span", "ALTER TABLE span ADD CONSTRAINT u UNIQUE (a);", 1},
		{"ADD PRIMARY KEY on span_link", `ALTER TABLE ONLY "span_link" ADD PRIMARY KEY (a);`, 1},
		{"ADD UNIQUE USING INDEX", "ALTER TABLE span ADD CONSTRAINT u UNIQUE USING INDEX u_idx;", 0},
		{"ADD UNIQUE annotated", "-- migration-check: allow non-concurrent-index -- empty\nALTER TABLE span ADD UNIQUE (a);", 0},
		{"ADD UNIQUE on a small table", "ALTER TABLE organization ADD UNIQUE (a);", 0},
		{"ADD PRIMARY KEY on a table created here", "CREATE TABLE span_x (a int);\nALTER TABLE span_x ADD PRIMARY KEY (a);", 0},
		{"ADD COLUMN UNIQUE on span", "ALTER TABLE span ADD COLUMN x int UNIQUE;", 1},
		{"ADD PRIMARY KEY column on span", "ALTER TABLE span ADD x int PRIMARY KEY;", 1},
		{"plain ADD COLUMN on span", "ALTER TABLE span ADD COLUMN x int;", 0},
		{"ADD COLUMN UNIQUE on a small table", "ALTER TABLE organization ADD COLUMN x int UNIQUE;", 0},
		// rule 2: destructive DDL
		{"DROP TABLE", "DROP TABLE foo;", 1},
		{"DROP COLUMN", `ALTER TABLE "foo" DROP COLUMN bar;`, 1},
		{"RENAME TO", "ALTER TABLE foo RENAME TO baz;", 1},
		{"RENAME COLUMN", "ALTER TABLE foo RENAME COLUMN a TO b;", 1},
		{"RENAME CONSTRAINT is not destructive", "ALTER TABLE foo RENAME CONSTRAINT a TO b;", 0},
		{"DROP with an annotation", ann + "ALTER TABLE foo DROP COLUMN bar;", 0},
		{"comments and strings are ignored", "-- DROP TABLE foo;\nSELECT 'DROP TABLE foo';\nALTER TABLE foo ADD COLUMN a int;", 0},
		{"DROP of a bare quoted column", `ALTER TABLE foo DROP "bar";`, 1},
		{"DROP IF EXISTS column", "ALTER TABLE foo DROP IF EXISTS bar;", 1},
		{"DROP CONSTRAINT", "ALTER TABLE foo DROP CONSTRAINT c;", 0},
		{"DROP DEFAULT", "ALTER TABLE foo ALTER COLUMN a DROP DEFAULT;", 0},
		{"DROP NOT NULL", "ALTER TABLE foo ALTER COLUMN a DROP NOT NULL;", 0},
		{"DROP EXPRESSION", "ALTER TABLE foo ALTER COLUMN a DROP EXPRESSION;", 0},
		{"DROP IDENTITY", "ALTER TABLE foo ALTER COLUMN a DROP IDENTITY;", 0},
		// rule 3: writes to ledger tables
		{"UPDATE evidence_event", "UPDATE evidence_event SET x = 1;", 1},
		{"DELETE FROM span_rebuild_cursor", `DELETE FROM "public"."span_rebuild_cursor";`, 1},
		{"TRUNCATE with a guarded table", "TRUNCATE TABLE foo, evidence_chain_head CASCADE;", 1},
		{"UPDATE with an annotation", "-- migration-check: allow ledger-write -- backfill of a new column\nUPDATE evidence_event SET x = 1;", 0},
		{"UPDATE of another table", "UPDATE organization SET x = 1;", 0},
		{"write inside a function body", "CREATE FUNCTION f() RETURNS void AS $body$\nBEGIN\n  DELETE FROM evidence_event;\nEND;\n$body$ LANGUAGE plpgsql;", 0},
		{"write inside a DO block", "DO $$ BEGIN UPDATE evidence_event SET x = 1; END $$;", 0},
		{"REVOKE privilege list", "REVOKE UPDATE, DELETE, TRUNCATE ON evidence_event FROM app;", 0},
		{"GRANT privilege list", "GRANT UPDATE ON evidence_event TO app;", 0},
		{"writing CTE with DELETE", "WITH d AS (DELETE FROM evidence_event RETURNING 1) SELECT * FROM d;", 1},
		{"writing CTE with UPDATE", "WITH u AS (UPDATE span_rebuild_cursor SET last_seq = 0 RETURNING 1) SELECT 1;", 1},
		{"upsert DO UPDATE", "INSERT INTO evidence_chain_head (a) VALUES (1) ON CONFLICT (a) DO UPDATE SET a = 2;", 1},
		{"plain INSERT", "INSERT INTO evidence_chain_head (a) VALUES (1);", 0},
		{"read-only CTE", "WITH r AS (SELECT 1) SELECT * FROM r;", 0},
		{"string that mentions a write", "WITH r AS (SELECT 'DELETE FROM evidence_event') SELECT 1;", 0},
		// annotations
		{"unknown rule", "-- migration-check: allow nothing -- why\nSELECT 1;", 1},
		{"empty reason", "-- migration-check: allow destructive --\nSELECT 1;", 1},
		{"no reason", "-- migration-check: allow destructive\nSELECT 1;", 1},
		{"malformed line", "-- migration-check: whatever\nSELECT 1;", 1},
		{"annotation waives only the statement below", "-- migration-check: allow destructive -- reason\nSELECT 1;\nDROP TABLE foo;", 2},
		{"another comment breaks the annotation", ann + "-- note\nDROP TABLE foo;", 2},
		{"a second annotation is unused", ann + "-- migration-check: allow ledger-write -- r\nDROP TABLE foo;", 1},
		{"one annotation covers one statement", ann + "DROP TABLE a; DROP TABLE b;", 1},
		{"two annotations cover two statements", ann + "DROP TABLE a;\n" + ann + "DROP TABLE b;", 0},
		{"unused annotation before SELECT", ann + "SELECT 1;", 1},
		{"unused annotation alone", ann, 1},
		{"used annotation", ann + "DROP TABLE a;", 0},
		{"annotation inside a string", "SELECT '\n-- migration-check: allow destructive -- r\n';\nDROP TABLE foo;", 1},
		{"annotation inside a dollar quote", "DO $$\n-- migration-check: allow destructive -- r\n$$;\nDROP TABLE foo;", 1},
		// masking
		{"E-string escape", `SELECT E'it\'s'; DROP TABLE foo;`, 1},
		{"dollar tag with digits", "DO $a1$ DROP TABLE foo; $a1$; DROP TABLE bar;", 1},
		{"doubled quote in a table name", `ALTER TABLE "a""b" DROP COLUMN c;`, 1},
		{"CRLF", "-- migration-check: allow destructive -- r\r\nDROP TABLE a;\r\n", 0},
		// migrations that contain CONCURRENTLY
		{"CONCURRENTLY with another statement", noTx + "CREATE INDEX CONCURRENTLY a ON span (x);\nALTER TABLE foo ADD COLUMN b int;", 1},
		{"CONCURRENTLY with an annotated DROP", noTx + "CREATE INDEX CONCURRENTLY a ON span (x);\n" + ann + "DROP TABLE foo;", 1},
		{"CONCURRENTLY without NO TRANSACTION", "CREATE INDEX CONCURRENTLY a ON span (x);", 1},
		{"only index statements", noTx + strings.Join([]string{
			"CREATE UNIQUE INDEX CONCURRENTLY a ON span (x);",
			"DROP INDEX CONCURRENTLY b;",
			"REINDEX INDEX CONCURRENTLY c;",
			"ALTER TABLE span ADD CONSTRAINT u UNIQUE USING INDEX a;",
		}, "\n"), 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := findRuleProblems(sampleName, c.sql); len(got) != c.want {
				t.Fatalf("want %d problems, got %d: %v", c.want, len(got), got)
			}
		})
	}
}

func TestUnclosedConstructsFailClosed(t *testing.T) {
	for _, sql := range []string{"SELECT 'open; DROP TABLE foo;", "DO $x$ never closed;", `SELECT "open;`, "SELECT 1; /* open"} {
		got := findRuleProblems(sampleName, sql)
		if len(got) != 1 || !strings.Contains(got[0], "cannot parse") {
			t.Errorf("%q: want one parse problem, got %v", sql, got)
		}
	}
}

func TestHashMigration(t *testing.T) {
	lf := "-- note\nCREATE TABLE a (id int);\n"
	if hashMigration(strings.ReplaceAll(lf, "\n", "\r\n")) != hashMigration(lf) {
		t.Error("CRLF and LF text must hash the same")
	}
	if hashMigration("A;\r\n") == hashMigration("B;\n") {
		t.Error("a real change must change the hash")
	}
	if hashMigration("-- +goose Up\nA;") == hashMigration("A;") {
		t.Error("a goose directive must be part of the hash")
	}
	if hashMigration("-- +goose NO TRANSACTION\nA;") == hashMigration("-- +goose Up\nA;") {
		t.Error("a different goose directive must change the hash")
	}
}

func TestMigrationSetAndLock(t *testing.T) {
	released := migrationFile{"00005_old.sql", "-- note\nCREATE TABLE a (id int);\n"}
	lock := lockFile{"00005_old": hashMigration(released.sql)}
	t.Run("grandfathered index skips the rules", func(t *testing.T) {
		if got := findMigrationProblems([]migrationFile{{"00001_old.sql", "DROP TABLE foo;"}}, lockFile{}); len(got) != 0 {
			t.Fatal(got)
		}
		if got := findMigrationProblems([]migrationFile{{"00002_new.sql", "DROP TABLE foo;"}}, lockFile{}); len(got) != 1 {
			t.Fatal(got)
		}
	})
	t.Run("a comment edit passes, a change fails", func(t *testing.T) {
		if got := findMigrationProblems([]migrationFile{released}, lock); len(got) != 0 {
			t.Fatal(got)
		}
		commentOnly := migrationFile{released.name, "-- other note\n  -- more\nCREATE TABLE a (id int);\n"}
		if got := findMigrationProblems([]migrationFile{commentOnly}, lock); len(got) != 0 {
			t.Fatal(got)
		}
		changed := migrationFile{released.name, "-- note\nCREATE TABLE b (id int);\n"}
		if got := findMigrationProblems([]migrationFile{changed}, lock); len(got) != 1 {
			t.Fatal(got)
		}
	})
	t.Run("a locked migration that disappears fails", func(t *testing.T) {
		if got := findMigrationProblems(nil, lockFile{"00005_old": "abc"}); len(got) != 1 {
			t.Fatal(got)
		}
	})
	t.Run("update adds only missing entries", func(t *testing.T) {
		next := addToLock([]migrationFile{released, {"00001_first.sql", "SELECT 1;"}}, lockFile{"00005_old": "keep"})
		if next["00005_old"] != "keep" || next["00001_first"] != hashMigration("SELECT 1;") || len(next) != 2 {
			t.Fatal(next)
		}
	})
}
