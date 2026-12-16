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
    expect(rules(sql)).toHaveLength(2); // the DROP and the unused annotation
  });
  const ann = "-- migration-check: allow destructive -- reason\n";
  it("5a: other comments between the annotation and the statement break it", () => {
    expect(rules(`${ann}-- note\nDROP TABLE foo;`)).toHaveLength(2);
    expect(
      rules(
        `${ann}-- migration-check: allow ledger-write -- r\nDROP TABLE foo;`,
      ),
    ).toHaveLength(1); // only the ledger-write one is unused
  });
  it("5b: one annotation covers one statement", () => {
    expect(rules(`${ann}DROP TABLE a; DROP TABLE b;`)).toHaveLength(1);
    expect(rules(`${ann}DROP TABLE a;\n${ann}DROP TABLE b;`)).toEqual([]);
  });
  it("5c: an unused annotation is a problem", () => {
    expect(rules(`${ann}SELECT 1;`)).toHaveLength(1);
    expect(rules(`${ann}`)).toHaveLength(1);
    expect(rules(`${ann}DROP TABLE a;`)).toEqual([]);
  });
});

describe("rule 2 without the word COLUMN", () => {
  it("fails on DROP of a bare column name", () => {
    expect(rules('ALTER TABLE foo DROP "bar";')).toHaveLength(1);
    expect(rules("ALTER TABLE foo DROP IF EXISTS bar;")).toHaveLength(1);
  });
  it("passes on DROP CONSTRAINT, DEFAULT, NOT NULL, EXPRESSION and IDENTITY", () => {
    for (const a of [
      "DROP CONSTRAINT c",
      "ALTER COLUMN a DROP DEFAULT",
      "ALTER COLUMN a DROP NOT NULL",
      "ALTER COLUMN a DROP EXPRESSION",
      "ALTER COLUMN a DROP IDENTITY",
    ])
      expect(rules(`ALTER TABLE foo ${a};`)).toEqual([]);
  });
});

describe("rule 1 for constraints that build an index", () => {
  it("fails on ADD UNIQUE / PRIMARY KEY on a big table", () => {
    expect(rules("ALTER TABLE span ADD CONSTRAINT u UNIQUE (a);")).toHaveLength(
      1,
    );
    expect(
      rules('ALTER TABLE ONLY "span_link" ADD PRIMARY KEY (a);'),
    ).toHaveLength(1);
  });
  it("passes with USING INDEX, an annotation, a small table or a same-file CREATE TABLE", () => {
    expect(
      rules("ALTER TABLE span ADD CONSTRAINT u UNIQUE USING INDEX u_idx;"),
    ).toEqual([]);
    expect(
      rules(
        "-- migration-check: allow non-concurrent-index -- empty\nALTER TABLE span ADD UNIQUE (a);",
      ),
    ).toEqual([]);
    expect(rules("ALTER TABLE organization ADD UNIQUE (a);")).toEqual([]);
    expect(
      rules(
        "CREATE TABLE span_x (a int);\nALTER TABLE span_x ADD PRIMARY KEY (a);",
      ),
    ).toEqual([]);
  });
});

describe("rule 3 in CTEs and upserts", () => {
  it("fails on a writing CTE and on INSERT ... ON CONFLICT DO UPDATE", () => {
    expect(
      rules(
        "WITH d AS (DELETE FROM evidence_event RETURNING 1) SELECT * FROM d;",
      ),
    ).toHaveLength(1);
    expect(
      rules(
        "WITH u AS (UPDATE span_rebuild_cursor SET last_seq = 0 RETURNING 1) SELECT 1;",
      ),
    ).toHaveLength(1);
    expect(
      rules(
        "INSERT INTO evidence_chain_head (a) VALUES (1) ON CONFLICT (a) DO UPDATE SET a = 2;",
      ),
    ).toHaveLength(1);
  });
  it("passes on a plain INSERT, a read-only CTE and a string that mentions the write", () => {
    expect(rules("INSERT INTO evidence_chain_head (a) VALUES (1);")).toEqual(
      [],
    );
    expect(rules("WITH r AS (SELECT 1) SELECT * FROM r;")).toEqual([]);
    expect(
      rules("WITH r AS (SELECT 'DELETE FROM evidence_event') SELECT 1;"),
    ).toEqual([]);
  });
});

describe("rule 7: CREATE TABLE IF NOT EXISTS", () => {
  it("does not exempt the table", () => {
    expect(
      rules(
        "CREATE TABLE IF NOT EXISTS span_x (a int);\nCREATE INDEX i ON span_x (a);",
      ),
    ).toHaveLength(1);
  });
  it("a plain CREATE TABLE does", () => {
    expect(
      rules("CREATE TABLE span_x (a int);\nCREATE INDEX i ON span_x (a);"),
    ).toEqual([]);
  });
});

describe("masking", () => {
  it("handles E-string escapes, tags with digits and doubled quotes", () => {
    expect(rules("SELECT E'it\\'s'; DROP TABLE foo;")).toHaveLength(1);
    expect(rules("DO $a1$ DROP TABLE foo; $a1$; DROP TABLE bar;")).toHaveLength(
      1,
    );
    expect(rules('ALTER TABLE "a""b" DROP COLUMN c;')).toHaveLength(1);
  });
  it("fails closed when a construct is not closed", () => {
    expect(rules("SELECT 'open; DROP TABLE foo;")[0]).toContain("cannot parse");
    expect(rules("DO $x$ never closed;")[0]).toContain("cannot parse");
    expect(rules('SELECT "open;')[0]).toContain("cannot parse");
  });
});

describe("CRLF", () => {
  const sql = "-- note\nCREATE TABLE a (id int);\n";
  it("hashes CRLF and LF text the same and parses CRLF files", () => {
    expect(hashMigration(sql.replace(/\n/g, "\r\n"))).toBe(hashMigration(sql));
    expect(
      rules("-- migration-check: allow destructive -- r\r\nDROP TABLE a;\r\n"),
    ).toEqual([]);
  });
  it("still fails a real change", () => {
    expect(hashMigration("A;\r\n")).not.toBe(hashMigration("B;\n"));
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

describe("migrations that contain CONCURRENTLY", () => {
  it("fails when another statement shares the file, even with an annotation", () => {
    const sql =
      "CREATE INDEX CONCURRENTLY a ON span (x);--> statement-breakpoint\nALTER TABLE foo ADD COLUMN b int;";
    expect(rules(sql)).toHaveLength(1);
    expect(
      rules(
        "CREATE INDEX CONCURRENTLY a ON span (x);\n-- migration-check: allow destructive -- r\nDROP TABLE foo;",
      ).length,
    ).toBeGreaterThan(0);
  });
  it("passes with only index statements", () => {
    const sql = [
      "CREATE UNIQUE INDEX CONCURRENTLY a ON span (x);",
      "DROP INDEX CONCURRENTLY b;",
      "REINDEX INDEX CONCURRENTLY c;",
      "ALTER TABLE span ADD CONSTRAINT u UNIQUE USING INDEX a;",
    ].join("\n--> statement-breakpoint\n");
    expect(rules(sql)).toEqual([]);
  });
});

describe("doubled quotes in identifiers", () => {
  it("still sees the table of an index with a doubled-quote name", () => {
    expect(rules('CREATE INDEX "a""b" ON "span" (x);')).toHaveLength(1);
    expect(rules('CREATE INDEX "a""b" ON "organization" (x);')).toEqual([]);
  });
});

describe("inline column constraints on big tables", () => {
  it("fails on ADD COLUMN ... UNIQUE / PRIMARY KEY", () => {
    expect(rules("ALTER TABLE span ADD COLUMN x int UNIQUE;")).toHaveLength(1);
    expect(rules("ALTER TABLE span ADD x int PRIMARY KEY;")).toHaveLength(1);
  });
  it("passes on a plain column or a small table", () => {
    expect(rules("ALTER TABLE span ADD COLUMN x int;")).toEqual([]);
    expect(rules("ALTER TABLE organization ADD COLUMN x int UNIQUE;")).toEqual(
      [],
    );
  });
});

describe("RENAME CONSTRAINT", () => {
  it("is not destructive, a column or table rename is", () => {
    expect(rules("ALTER TABLE foo RENAME CONSTRAINT a TO b;")).toEqual([]);
    expect(rules("ALTER TABLE foo RENAME COLUMN a TO b;")).toHaveLength(1);
  });
});

describe("annotations inside strings", () => {
  it("are ignored", () => {
    const sql =
      "SELECT '\n-- migration-check: allow destructive -- r\n';\nDROP TABLE foo;";
    expect(rules(sql)).toHaveLength(1);
    const dollar =
      "DO $$\n-- migration-check: allow destructive -- r\n$$;\nDROP TABLE foo;";
    expect(rules(dollar)).toHaveLength(1);
  });
});
