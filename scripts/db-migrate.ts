// Applies the drizzle migrations as the owner role: `pnpm db:migrate`, and in the production image (bundled with
// postgres, run as `migrate`). Keeps the drizzle bookkeeping (`drizzle.__drizzle_migrations`, same hash and row
// shape), so a database migrated by drizzle continues here and the other way round. It differs from drizzle's
// migrator in three ways: one transaction per migration (not one for all), an advisory lock so concurrent runs
// wait for each other, and migrations with `CREATE INDEX CONCURRENTLY` run outside a transaction.
// Usage: CTXFLOW_DATABASE_MIGRATION_URL=postgres://ctxflow:...@host/ctxflow node scripts/db-migrate.ts [migrations-dir]
import { createHash } from "node:crypto";
import { readFileSync } from "node:fs";
import postgres from "postgres";

/** Fixed key of the session advisory lock that serializes migration runs on one database. */
const LOCK_KEY = "ctxflow:db-migrate";
/** Longest a transactional migration waits for a table lock before it fails (a stuck session must not block it forever). */
const LOCK_TIMEOUT_MS = 10_000;

interface Migration {
  tag: string;
  /** Journal `when`: the bookkeeping `created_at`. */
  when: number;
  /** sha256 of the whole file, as drizzle computes it. */
  hash: string;
  statements: string[];
  /** The SQL (comments ignored) has a CONCURRENTLY statement: it cannot run in a transaction. */
  concurrent: boolean;
}

interface Journal {
  entries: { tag: string; when: number }[];
}

/** Reads the journal and the SQL files like drizzle's `readMigrationFiles`. */
function readMigrations(folder: string): Migration[] {
  const journal = JSON.parse(
    readFileSync(`${folder}/meta/_journal.json`, "utf8"),
  ) as Journal;
  return journal.entries.map(({ tag, when }) => {
    const text = readFileSync(`${folder}/${tag}.sql`, "utf8");
    const statements = text
      .split("--> statement-breakpoint")
      .filter((statement) => withoutComments(statement).trim() !== "");
    return {
      tag,
      when,
      hash: createHash("sha256").update(text).digest("hex"),
      statements,
      concurrent: /\bconcurrently\b/i.test(withoutComments(text)),
    };
  });
}

/** The SQL without `--` line comments and block comments. */
function withoutComments(sql: string): string {
  return sql.replace(/\/\*[\s\S]*?\*\//g, " ").replace(/--[^\n]*/g, " ");
}

/** Index name (raw, quoted or not) of a `CREATE [UNIQUE] INDEX CONCURRENTLY [IF NOT EXISTS] name` statement. */
function concurrentIndexName(statement: string): string | undefined {
  const head = /^\s*create\s+(?:unique\s+)?index\s+concurrently\s+/i;
  const sql = withoutComments(statement);
  if (!head.test(sql)) return undefined;
  const rest = sql.replace(head, "").replace(/^if\s+not\s+exists\s+/i, "");
  return /^(?:"[^"]+"|\w+)/.exec(rest)?.[0];
}

/**
 * Runs the statements of a CONCURRENTLY migration one by one, outside a transaction. A rerun after a failure
 * is safe: an INVALID index left by the failed build is dropped and rebuilt, a valid one is skipped.
 */
async function runConcurrent(
  sql: postgres.Sql,
  statements: string[],
): Promise<void> {
  for (const statement of statements) {
    const name = concurrentIndexName(statement);
    if (name !== undefined) {
      const [index] = await sql<{ valid: boolean; ref: string }[]>`
        select i.indisvalid as valid, i.indexrelid::regclass::text as ref
        from pg_index i where i.indexrelid = to_regclass(${name})`;
      if (index?.valid) continue;
      if (index) await sql.unsafe(`drop index concurrently ${index.ref}`);
    }
    await sql.unsafe(statement);
  }
}

/** Applies one migration and records it; the bookkeeping row is last, so a failure leaves the migration pending. */
async function apply(sql: postgres.Sql, migration: Migration): Promise<void> {
  const record = (
    tx: postgres.Sql | postgres.TransactionSql,
  ): postgres.PendingQuery<postgres.Row[]> =>
    tx`insert into drizzle.__drizzle_migrations ("hash", "created_at") values (${migration.hash}, ${migration.when})`;
  if (migration.concurrent) {
    await runConcurrent(sql, migration.statements);
    await record(sql);
    return;
  }
  await sql.begin(async (tx) => {
    await tx.unsafe(`set local lock_timeout = ${LOCK_TIMEOUT_MS}`);
    for (const statement of migration.statements) await tx.unsafe(statement);
    await record(tx);
  });
}

/** Applies the pending migrations of `folder`; returns the tags it applied. */
async function migrate(sql: postgres.Sql, folder: string): Promise<string[]> {
  const migrations = readMigrations(folder);
  await sql`select pg_advisory_lock(hashtextextended(${LOCK_KEY}, 0))`;
  try {
    await sql`create schema if not exists drizzle`;
    await sql`create table if not exists drizzle.__drizzle_migrations (
      id serial primary key, hash text not null, created_at bigint)`;
    // Read after taking the lock: a concurrent run may have applied everything while this one waited.
    const [last] = await sql<{ created_at: string | null }[]>`
      select created_at from drizzle.__drizzle_migrations order by created_at desc limit 1`;
    const applied: string[] = [];
    for (const migration of migrations) {
      if (last && Number(last.created_at) >= migration.when) continue;
      await apply(sql, migration);
      console.log(`migrate: applied ${migration.tag}`);
      applied.push(migration.tag);
    }
    return applied;
  } finally {
    await sql`select pg_advisory_unlock(hashtextextended(${LOCK_KEY}, 0))`;
  }
}

const url = process.env.CTXFLOW_DATABASE_MIGRATION_URL;
if (!url) {
  console.error(
    "migrate: CTXFLOW_DATABASE_MIGRATION_URL is not set (owner role URL).",
  );
  process.exit(1);
}
const folder = process.argv[2] ?? "server/db/migrations";

const client = postgres(url, { max: 1, onnotice: () => undefined });
try {
  const applied = await migrate(client, folder);
  if (applied.length === 0) console.log("migrate: nothing to apply.");
} catch (error) {
  console.error("migrate:", error instanceof Error ? error.message : error);
  process.exitCode = 1;
} finally {
  await client.end();
}
