import { describe, expect, it } from "vitest";
import {
  addToLock,
  findMigrationProblems,
  findRuleProblems,
  hashMigration,
} from "../../scripts/check-migrations.ts";

const NAME = "0102_sample.sql";
const rules = (sql: string): string[] => findRuleProblems(NAME, sql);

describe("rule 1: concurrent index on big tables", () => {
  it("fails without CONCURRENTLY, also for quoted and schema-qualified names", () => {
    expect(rules('CREATE INDEX a_idx ON "public"."span" (x);')).toHaveLength(1);
    expect(
      rules("CREATE UNIQUE INDEX IF NOT EXISTS a ON ONLY span_text (x);"),
    ).toHaveLength(1);
    expect(rules("CREATE INDEX a ON evidence_event (x);")).toHaveLength(1);
    expect(rules("CREATE INDEX a ON end_user_trace (x);")).toHaveLength(1);
  });
  it("passes with CONCURRENTLY, on a small table, or with an annotation", () => {
    expect(rules("CREATE INDEX CONCURRENTLY a ON span (x);")).toEqual([]);
    expect(rules("CREATE INDEX a ON organization (x);")).toEqual([]);
    expect(
      rules(
        "-- migration-check: allow non-concurrent-index -- table is empty on every install\nCREATE INDEX a ON span (x);",
      ),
    ).toEqual([]);
  });
  it("passes when the table is created in the same file", () => {
    const sql =
      'CREATE TABLE "span_extra" (id int);\n--> statement-breakpoint\nCREATE INDEX a ON "span_extra" (id);';
    expect(rules(sql)).toEqual([]);
  });
});

describe("rule 2: destructive DDL", () => {
  it("fails on DROP TABLE, DROP COLUMN and RENAME", () => {
    expect(rules("DROP TABLE foo;")).toHaveLength(1);
    expect(rules('ALTER TABLE "foo" DROP COLUMN bar;')).toHaveLength(1);
    expect(rules("ALTER TABLE foo RENAME TO baz;")).toHaveLength(1);
    expect(rules("ALTER TABLE foo RENAME COLUMN a TO b;")).toHaveLength(1);
  });
  it("passes with an annotation and ignores comments and strings", () => {
    expect(
      rules(
        "-- migration-check: allow destructive -- column unused since the last release\nALTER TABLE foo DROP COLUMN bar;",
      ),
    ).toEqual([]);
    expect(
      rules(
        "-- DROP TABLE foo;\nSELECT 'DROP TABLE foo';\nALTER TABLE foo ADD COLUMN a int;",
      ),
    ).toEqual([]);
  });
});

describe("rule 3: writes to ledger and control tables", () => {
  it("fails on a top-level UPDATE, DELETE or TRUNCATE", () => {
    expect(rules("UPDATE evidence_event SET x = 1;")).toHaveLength(1);
    expect(rules('DELETE FROM "public"."span_rebuild_cursor";')).toHaveLength(
      1,
    );
    expect(
      rules("TRUNCATE TABLE foo, evidence_chain_head CASCADE;"),
    ).toHaveLength(1);
    expect(
      rules("UPDATE drizzle.__drizzle_migrations SET hash = 'x';"),
    ).toHaveLength(1);
  });
  it("passes with an annotation, on other tables, and inside function bodies", () => {
    expect(
      rules(
        "-- migration-check: allow ledger-write -- backfill of a new column\nUPDATE evidence_event SET x = 1;",
      ),
    ).toEqual([]);
    expect(rules("UPDATE organization SET x = 1;")).toEqual([]);
    const fn =
      "CREATE FUNCTION f() RETURNS void AS $body$\nBEGIN\n  DELETE FROM evidence_event;\nEND;\n$body$ LANGUAGE plpgsql;";
    expect(rules(fn)).toEqual([]);
    expect(
      rules("DO $$ BEGIN UPDATE evidence_event SET x = 1; END $$;"),
    ).toEqual([]);
  });
  it("does not treat privilege lists as writes", () => {
    expect(
      rules("REVOKE UPDATE, DELETE, TRUNCATE ON evidence_event FROM app;"),
    ).toEqual([]);
    expect(rules("GRANT UPDATE ON evidence_event TO app;")).toEqual([]);
  });
});

describe("annotations", () => {
  it("rejects an unknown rule, an empty reason and a malformed line", () => {
    expect(
      rules("-- migration-check: allow nothing -- why\nSELECT 1;"),
    ).toHaveLength(1);
    expect(
      rules("-- migration-check: allow destructive --\nSELECT 1;"),
    ).toHaveLength(1);
    expect(
      rules("-- migration-check: allow destructive\nSELECT 1;"),
    ).toHaveLength(1);
    expect(rules("-- migration-check: whatever\nSELECT 1;")).toHaveLength(1);
  });
  it("only waives the statement directly below", () => {
    const sql =
      "-- migration-check: allow destructive -- reason\nSELECT 1;\nDROP TABLE foo;";
    expect(rules(sql)).toHaveLength(1);
  });
});

describe("migration set and lock", () => {
  const released = {
    name: "0005_old.sql",
    sql: "-- note\nCREATE TABLE a (id int);\n",
  };

  it("grandfathers migrations up to 0101 but still applies the lock", () => {
    const old = { name: "0050_old.sql", sql: "DROP TABLE foo;" };
    expect(findMigrationProblems([old], {})).toEqual([]);
    expect(
      findMigrationProblems(
        [{ name: "0102_new.sql", sql: "DROP TABLE foo;" }],
        {},
      ),
    ).toHaveLength(1);
  });
  it("fails when a locked migration changes, passes when only a comment does", () => {
    const lock = { "0005_old": hashMigration(released.sql) };
    expect(findMigrationProblems([released], lock)).toEqual([]);
    const commentOnly = {
      ...released,
      sql: "-- other note\n  -- more\nCREATE TABLE a (id int);\n",
    };
    expect(findMigrationProblems([commentOnly], lock)).toEqual([]);
    const changed = { ...released, sql: "-- note\nCREATE TABLE b (id int);\n" };
    expect(findMigrationProblems([changed], lock)).toHaveLength(1);
  });
  it("keeps statement-breakpoint lines in the hash", () => {
    expect(hashMigration("A;\n--> statement-breakpoint\nB;")).not.toBe(
      hashMigration("A;\nB;"),
    );
  });
  it("fails when a locked migration disappears", () => {
    expect(findMigrationProblems([], { "0005_old": "abc" })).toHaveLength(1);
  });
  it("adds only missing entries to the lock, sorted", () => {
    const lock = { "0005_old": "keep" };
    const next = addToLock(
      [released, { name: "0001_first.sql", sql: "SELECT 1;" }],
      lock,
    );
    expect(Object.keys(next)).toEqual(["0001_first", "0005_old"]);
    expect(next["0005_old"]).toBe("keep");
  });
});
