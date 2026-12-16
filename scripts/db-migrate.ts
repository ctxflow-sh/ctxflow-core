// Applies the drizzle migrations as the owner role: `pnpm db:migrate`, and in the production image (bundled with
// postgres, run as `migrate`). Keeps the drizzle bookkeeping (`drizzle.__drizzle_migrations`, same hash and row
// shape), so a database migrated by drizzle continues here and the other way round. It differs from drizzle's
// migrator in three ways:
// - One transaction per migration (not one for all): a failure leaves the earlier migrations applied.
// - A session advisory lock, so concurrent runs wait for each other and then find nothing pending.
// - Migrations with CONCURRENTLY statements run outside a transaction, statement by statement. Such a migration may
//   hold only these statements: CREATE [UNIQUE] INDEX CONCURRENTLY, DROP INDEX CONCURRENTLY, REINDEX ... CONCURRENTLY
//   and ALTER TABLE ... ADD CONSTRAINT ... USING INDEX. Anything else is refused before any statement runs (put it in
//   its own migration), because a failure half way cannot be rolled back. Each allowed statement is safe to rerun:
//   an INVALID index left by a failed build is dropped and rebuilt, an existing valid index, a missing index to drop
//   and an existing constraint are skipped. The authoring-time check (scripts/check-migrations.ts,
//   CONCURRENT_FILE_STATEMENT_RES) keeps the same list: change both together.
// The URL must be a direct connection to Postgres, not a transaction-mode pooler: the lock and CONCURRENTLY need
// one session for the whole run.
// Usage: CTXFLOW_DATABASE_MIGRATION_URL=postgres://ctxflow:...@host/ctxflow node scripts/db-migrate.ts [migrations-dir]
import { createHash } from "node:crypto";
import { readFileSync } from "node:fs";
import postgres from "postgres";

/** Fixed key of the session advisory lock that serializes migration runs on one database. */
const LOCK_KEY = "ctxflow:db-migrate";
/** Longest a transactional migration waits for a table lock before it fails (a stuck session must not block it forever). */
const LOCK_TIMEOUT_MS = 10_000;

const IDENT = String.raw`(?:"(?:[^"]|"")+"|\w+)`;
const QNAME = String.raw`${IDENT}(?:\s*\.\s*${IDENT})?`;
const CREATE_INDEX = new RegExp(
  String.raw`^create\s+(?:unique\s+)?index\s+concurrently\s+(?:if\s+not\s+exists\s+)?((?!on\b)${QNAME})?(?:\s+on\s+(?:only\s+)?(${QNAME}))?`,
  "i",
);
const DROP_INDEX = new RegExp(
  String.raw`^drop\s+index\s+concurrently\s+(if\s+exists\s+)?(${QNAME})?`,
  "i",
);
const REINDEX =
  /^reindex\s+(?:\([^)]*\)\s+)?(?:index|table|schema|database|system)\s+concurrently\b/i;
const ADD_CONSTRAINT = new RegExp(
  String.raw`^alter\s+table\s+(?:if\s+exists\s+)?(?:only\s+)?(${QNAME})\s+add\s+constraint\s+(${IDENT})\s+(?:unique|primary\s+key)\s+using\s+index\s+(${QNAME})`,
  "i",
);

/** A statement of a CONCURRENTLY migration; names are raw SQL text (Postgres parses the quoting). */
type Step =
  | { kind: "create-index"; name?: string; table?: string }
  | { kind: "drop-index"; name?: string; ifExists: boolean }
  | { kind: "reindex" }
  | {
      kind: "add-constraint";
      table: string;
      constraint: string;
      index: string;
    };

interface Migration {
  tag: string;
  /** Journal `when`: the bookkeeping `created_at`. */
  when: number;
  /** sha256 of the whole file, as drizzle computes it. */
  hash: string;
  statements: string[];
  /** One step per statement when the migration has CONCURRENTLY statements (it runs outside a transaction). */
  steps?: Step[];
}

interface JournalEntry {
  tag: string;
  when: number;
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null;
}

/** Parses `meta/_journal.json`, checking the fields this script uses. */
function parseJournal(text: string): JournalEntry[] {
  const data: unknown = JSON.parse(text);
  const entries: unknown = isRecord(data) ? data.entries : undefined;
  if (!Array.isArray(entries))
    throw new Error("meta/_journal.json: no entries");
  return entries.map((entry: unknown): JournalEntry => {
    if (
      !isRecord(entry) ||
      typeof entry.tag !== "string" ||
      typeof entry.when !== "number"
    ) {
      throw new Error("meta/_journal.json: an entry has no tag or when");
    }
    return { tag: entry.tag, when: entry.when };
  });
}

/** The SQL without `--` line comments and block comments. */
function withoutComments(sql: string): string {
  return sql.replace(/\/\*[\s\S]*?\*\//g, " ").replace(/--[^\n]*/g, " ");
}

/** The first line(s) of a statement, for messages. */
function excerpt(statement: string): string {
  const lines = withoutComments(statement)
    .split("\n")
    .map((line) => line.trim())
    .filter((line) => line !== "");
  return lines.slice(0, 2).join(" ").slice(0, 160);
}

/** Classifies a statement by its leading tokens; `nonTransactional` is true for the ones that cannot run in a transaction. */
function classify(
  statement: string,
): { step: Step; nonTransactional: boolean } | undefined {
  const sql = withoutComments(statement).trim();
  const create = CREATE_INDEX.exec(sql);
  if (create) {
    const [, name, table] = create;
    return {
      step: { kind: "create-index", name, table },
      nonTransactional: true,
    };
  }
  const drop = DROP_INDEX.exec(sql);
  if (drop) {
    const step: Step = {
      kind: "drop-index",
      name: drop[2],
      ifExists: !!drop[1],
    };
    return { step, nonTransactional: true };
  }
  if (REINDEX.test(sql))
    return { step: { kind: "reindex" }, nonTransactional: true };
  const add = ADD_CONSTRAINT.exec(sql);
  if (add?.[1] !== undefined && add[2] !== undefined && add[3] !== undefined) {
    const step: Step = {
      kind: "add-constraint",
      table: add[1],
      constraint: add[2],
      index: add[3],
    };
    return { step, nonTransactional: false };
  }
  return undefined;
}

/** Reads the journal and the SQL files like drizzle's `readMigrationFiles`, and classifies the statements. */
function readMigrations(folder: string): Migration[] {
  const journal = parseJournal(
    readFileSync(`${folder}/meta/_journal.json`, "utf8"),
  );
  return journal.map(({ tag, when }) => {
    const text = readFileSync(`${folder}/${tag}.sql`, "utf8");
    const statements = text
      .split("--> statement-breakpoint")
      .filter((statement) => withoutComments(statement).trim() !== "");
    const classes = statements.map(classify);
    const migration: Migration = {
      tag,
      when,
      hash: createHash("sha256").update(text).digest("hex"),
      statements,
    };
    if (!classes.some((found) => found?.nonTransactional)) return migration;
    const steps: Step[] = [];
    classes.forEach((found, index) => {
      if (!found) {
        throw new Error(
          `${tag}: "${excerpt(statements[index] ?? "")}" cannot share a migration with CONCURRENTLY statements ` +
            "(they run outside a transaction, so a failure could not be rolled back); move it to its own migration",
        );
      }
      if (found.step.kind === "create-index" && found.step.name === undefined) {
        throw new Error(
          `${tag}: "${excerpt(statements[index] ?? "")}" has no index name; ` +
            "name the index, so that a rerun after a failure can find it",
        );
      }
      steps.push(found.step);
    });
    return { ...migration, steps };
  });
}

/** Finds an index by name; with `table` an unqualified name is looked up in the schema of that table. */
async function findIndex(
  sql: postgres.Sql,
  name: string,
  table: string | undefined,
): Promise<{ valid: boolean; ref: string } | undefined> {
  const [row] =
    table === undefined
      ? await sql<{ valid: boolean; ref: string }[]>`
        select i.indisvalid as valid, format('%I.%I', n.nspname, c.relname) as ref
        from pg_index i join pg_class c on c.oid = i.indexrelid
        join pg_namespace n on n.oid = c.relnamespace
        where i.indexrelid = to_regclass(${name})`
      : await sql<{ valid: boolean; ref: string }[]>`
        select i.indisvalid as valid, format('%I.%I', n.nspname, c.relname) as ref
        from pg_index i join pg_class c on c.oid = i.indexrelid
        join pg_namespace n on n.oid = c.relnamespace,
        (select parse_ident(${name}::text) as p) as parts
        where c.relname = parts.p[cardinality(parts.p)]
          and n.oid = case when cardinality(parts.p) > 1
            then to_regnamespace(quote_ident(parts.p[1]))::oid
            else (select relnamespace from pg_class where oid = to_regclass(${table}::text)) end`;
  return row;
}

/** True when the table has a constraint of that name. */
async function hasConstraint(
  sql: postgres.Sql,
  table: string,
  constraint: string,
): Promise<boolean> {
  const [found] = await sql`
    select 1 from pg_constraint
    where conrelid = to_regclass(${table}::text)
      and conname = (parse_ident(${constraint}::text))[1]`;
  return found !== undefined;
}

/**
 * Runs step `at` of a CONCURRENTLY migration, skipping it when a previous run already did its work. A unique index
 * turned into a constraint by a later step of the same migration lives under the constraint name: not recreated.
 */
async function runStep(
  sql: postgres.Sql,
  steps: Step[],
  at: number,
  statement: string,
): Promise<void> {
  const step = steps[at];
  if (step?.kind === "create-index" && step.name !== undefined) {
    const index = await findIndex(sql, step.name, step.table);
    if (index?.valid) return;
    if (index) await sql.unsafe(`drop index concurrently ${index.ref}`);
    else if (await isTurnedIntoConstraint(sql, steps.slice(at + 1), step.name))
      return;
  } else if (
    step?.kind === "drop-index" &&
    step.name !== undefined &&
    !step.ifExists
  ) {
    if (!(await findIndex(sql, step.name, undefined))) return;
  } else if (step?.kind === "add-constraint") {
    if (await hasConstraint(sql, step.table, step.constraint)) return;
    // ADD CONSTRAINT takes an ACCESS EXCLUSIVE lock: it must not wait forever like the CONCURRENTLY statements.
    await sql.unsafe(`set lock_timeout = ${LOCK_TIMEOUT_MS}`);
    try {
      await sql.unsafe(statement);
    } finally {
      await sql.unsafe("reset lock_timeout");
    }
    return;
  }
  await sql.unsafe(statement);
}

/** True when a later step adds a constraint on the index `name` and that constraint already exists. */
async function isTurnedIntoConstraint(
  sql: postgres.Sql,
  later: Step[],
  name: string,
): Promise<boolean> {
  for (const step of later) {
    if (
      step.kind === "add-constraint" &&
      step.index === name &&
      (await hasConstraint(sql, step.table, step.constraint))
    )
      return true;
  }
  return false;
}

/** Wraps a failure with the migration tag, the Postgres detail and the start of the failing statement. */
function failure(tag: string, statement: string, error: unknown): Error {
  const detail =
    error instanceof postgres.PostgresError && error.detail
      ? `\n  detail: ${error.detail}`
      : "";
  const message = error instanceof Error ? error.message : String(error);
  return new Error(
    `${tag}: ${message}${detail}\n  statement: ${excerpt(statement)}`,
    { cause: error },
  );
}

/** Applies one migration and records it; the bookkeeping row is last, so a failure leaves the migration pending. */
async function apply(sql: postgres.Sql, migration: Migration): Promise<void> {
  const { tag, statements, steps } = migration;
  const record = (
    tx: postgres.Sql | postgres.TransactionSql,
  ): postgres.PendingQuery<postgres.Row[]> =>
    tx`insert into drizzle.__drizzle_migrations ("hash", "created_at") values (${migration.hash}, ${migration.when})`;
  let current = "";
  try {
    if (steps) {
      for (const index of steps.keys()) {
        current = statements[index] ?? "";
        await runStep(sql, steps, index, current);
      }
      await record(sql);
      return;
    }
    await sql.begin(async (tx) => {
      await tx.unsafe(`set local lock_timeout = ${LOCK_TIMEOUT_MS}`);
      for (const statement of statements) {
        current = statement;
        await tx.unsafe(statement);
      }
      await record(tx);
    });
  } catch (error) {
    throw failure(tag, current, error);
  }
}

/**
 * Applies the pending migrations of `migrations`; returns the tags it applied. The advisory lock is a session lock:
 * it is released when the connection ends (also after a failure), so there is no explicit unlock to mask an error.
 */
async function migrate(
  sql: postgres.Sql,
  migrations: Migration[],
): Promise<string[]> {
  await sql`select pg_advisory_lock(hashtextextended(${LOCK_KEY}, 0))`;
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
}

const url = process.env.CTXFLOW_DATABASE_MIGRATION_URL;
if (!url) {
  console.error(
    "migrate: CTXFLOW_DATABASE_MIGRATION_URL is not set (owner role URL).",
  );
  process.exit(1);
}
if (!URL.canParse(url)) {
  // The text is not echoed: a malformed URL may still hold the password.
  console.error("migrate: CTXFLOW_DATABASE_MIGRATION_URL is not a valid URL.");
  process.exit(1);
}
const folder = process.argv[2] ?? "server/db/migrations";

let client: postgres.Sql | undefined;
try {
  // Read and check every migration before the first statement runs.
  const migrations = readMigrations(folder);
  client = postgres(url, {
    max: 1,
    // Notices of the migrations are shown; "already exists, skipping" of the bookkeeping DDL is not.
    onnotice: (notice) => {
      if (notice.code === "42P06" || notice.code === "42P07") return;
      console.log(`  notice: ${notice.message}`);
    },
  });
  const applied = await migrate(client, migrations);
  if (applied.length === 0) console.log("migrate: nothing to apply.");
} catch (error) {
  // Never print the URL: it holds the owner password.
  const message = error instanceof Error ? error.message : String(error);
  console.error("migrate:", message.replaceAll(url, "<url>"));
  process.exitCode = 1;
} finally {
  await client?.end();
}
