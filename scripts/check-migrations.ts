// Fails when a NEW migration (index above LAST_GRANDFATHERED) breaks the migration rules, or when a released one changed.
// Rules (each one can be waived with an annotation, see below):
//   1. `CREATE [UNIQUE] INDEX` on a big table (`evidence_event`, `span`, `span_*`, `end_user_trace`) must use
//      `CONCURRENTLY`, unless the table is created in the same file (it is empty then).
//   2. `DROP TABLE`, `ALTER TABLE ... DROP COLUMN` and `ALTER TABLE ... RENAME` need an annotation.
//   3. A top-level `UPDATE`, `DELETE` or `TRUNCATE` on a ledger or control table (WRITE_GUARDED_TABLES) needs an
//      annotation. Statements inside `$$ ... $$` bodies and `GRANT`/`REVOKE` privilege lists are not writes.
//   4. A migration listed in `server/db/migrations.lock.json` must keep its hash (the file without its whole-line SQL
//      comments, so a comment edit is free). `--update` adds the hashes of migrations the lock does not have yet and
//      never rewrites an entry.
// Annotation: a SQL comment on its own line directly above the statement, with a mandatory reason:
//   -- migration-check: allow <non-concurrent-index|destructive|ledger-write> -- <reason>
// Usage: pnpm check:migrations [--update]
import { createHash } from "node:crypto";
import { readdirSync, readFileSync, writeFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const ROOT = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const MIGRATIONS_DIR = resolve(ROOT, "server/db/migrations");
const LOCK_PATH = resolve(ROOT, "server/db/migrations.lock.json");

/** Migrations up to this index were written before the rules and are exempt from rules 1 to 3 (rule 4 still locks them). */
export const LAST_GRANDFATHERED = 101;

/** Tables that are big in production: an index on them must be built `CONCURRENTLY`. `span_*` is matched by prefix. */
const BIG_TABLES = new Set(["evidence_event", "span", "end_user_trace"]);

/**
 * Ledger and control tables that no migration may write to without an annotation: the append-only ledger
 * (`evidence_event`, its chain head and its retention floor, `server/db/schema/ledger.ts`), the projection cursor
 * (`span_rebuild_cursor`, `server/db/schema/trace.ts`) and the migrator's own journal table.
 */
export const WRITE_GUARDED_TABLES: ReadonlySet<string> = new Set([
  "evidence_event",
  "evidence_chain_head",
  "evidence_chain_floor",
  "span_rebuild_cursor",
  "drizzle.__drizzle_migrations",
]);

const RULES = ["non-concurrent-index", "destructive", "ledger-write"] as const;
type Rule = (typeof RULES)[number];

function isRule(value: string): value is Rule {
  return (RULES as readonly string[]).includes(value);
}

/** One migration file: its name (`0102_name.sql`) and its SQL text. */
export interface MigrationFile {
  name: string;
  sql: string;
}

/** Tag (file name without `.sql`) to the sha256 of the file without its whole-line comments. */
export type MigrationLock = Record<string, string>;

/** Hash of a migration, ignoring whole-line SQL comments (as the Docker image does) but keeping statement breakpoints. */
export function hashMigration(sql: string): string {
  const kept = sql
    .split("\n")
    .filter((l) => !/^\s*--/.test(l) || /-->\s*statement-breakpoint/.test(l));
  return createHash("sha256").update(kept.join("\n")).digest("hex");
}

/** End offset of the string literal that starts at `i` (`''` is an escaped quote). */
function stringEnd(sql: string, i: number): number {
  let j = i + 1;
  while (j < sql.length && !(sql[j] === "'" && sql[j + 1] !== "'"))
    j += sql[j] === "'" ? 2 : 1;
  return Math.min(j + 1, sql.length);
}

/** End offset of the comment, string literal or dollar-quoted body that starts at `i`; undefined when none starts there. */
function blankableEnd(sql: string, i: number): number | undefined {
  const rest = sql.slice(i);
  if (rest.startsWith("--")) {
    const nl = sql.indexOf("\n", i);
    return nl === -1 ? sql.length : nl;
  }
  if (rest.startsWith("/*")) {
    const end = sql.indexOf("*/", i + 2);
    return end === -1 ? sql.length : end + 2;
  }
  if (sql[i] === "'") return stringEnd(sql, i);
  const tag = /^\$[A-Za-z_]*\$/.exec(rest)?.[0];
  if (tag === undefined) return undefined;
  const end = sql.indexOf(tag, i + tag.length);
  return end === -1 ? undefined : end + tag.length;
}

/**
 * Replaces comments, string literals and dollar-quoted bodies with spaces (newlines kept), so keywords are matched on
 * real top-level SQL only and offsets still map to the source. Quoted identifiers are kept.
 */
function mask(sql: string): string {
  let out = "";
  let i = 0;
  while (i < sql.length) {
    const quoted = sql[i] === '"' ? sql.indexOf('"', i + 1) : -1;
    const end = quoted === -1 ? blankableEnd(sql, i) : undefined;
    const to = end ?? (quoted === -1 ? i + 1 : quoted + 1);
    const chunk = sql.slice(i, to);
    out += end === undefined ? chunk : chunk.replace(/[^\n]/g, " ");
    i = to;
  }
  return out;
}

const IDENT = String.raw`(?:"[^"]+"|[A-Za-z_]\w*)`;
const QNAME = String.raw`${IDENT}(?:\s*\.\s*${IDENT})?`;

/** `"public"."span"` to `span`; `drizzle.__drizzle_migrations` to `drizzle.__drizzle_migrations`. */
function normalizeName(raw: string): string {
  const parts = raw
    .split(".")
    .map((p) => p.trim())
    .map((p) => (p.startsWith('"') ? p.slice(1, -1) : p.toLowerCase()));
  const name = parts[parts.length - 1] ?? "";
  const schema = parts[0] ?? "";
  if (parts.length < 2 || schema === "public") return name;
  return `${schema}.${name}`;
}

function isBigTable(table: string): boolean {
  return BIG_TABLES.has(table) || table.startsWith("span_");
}

const CREATE_TABLE_RE = new RegExp(
  String.raw`\bcreate\s+(?:(?:global\s+|local\s+)?(?:temp|temporary)\s+|unlogged\s+)?table\s+(?:if\s+not\s+exists\s+)?(${QNAME})`,
  "gi",
);
const CREATE_INDEX_RE = new RegExp(
  String.raw`^create\s+(?:unique\s+)?index\s+(concurrently\s+)?(?:if\s+not\s+exists\s+)?(?:${IDENT}\s+)?on\s+(?:only\s+)?(${QNAME})`,
  "i",
);
const ALTER_TABLE_RE = new RegExp(
  String.raw`^alter\s+table\s+(?:if\s+exists\s+)?(?:only\s+)?${QNAME}`,
  "i",
);
const UPDATE_RE = new RegExp(String.raw`^update\s+(?:only\s+)?(${QNAME})`, "i");
const DELETE_RE = new RegExp(
  String.raw`^delete\s+from\s+(?:only\s+)?(${QNAME})`,
  "i",
);
const TRUNCATE_RE = /^truncate\s+(?:table\s+)?/i;
const ANNOTATION_RE = /^\s*--\s*migration-check:(.*)$/;

interface Statement {
  text: string;
  /** 1-based line of its first token. */
  line: number;
  /** Rules waived by the annotation lines directly above it. */
  allowed: Set<Rule>;
}

/** Parses the annotations of a file; returns the allowed rules per annotation line (1-based) and the format problems. */
function parseAnnotations(
  name: string,
  lines: string[],
): { byLine: Map<number, Rule>; problems: string[] } {
  const byLine = new Map<number, Rule>();
  const problems: string[] = [];
  lines.forEach((l, i) => {
    const m = ANNOTATION_RE.exec(l);
    if (!m) return;
    const body = (m[1] ?? "").trim();
    const parsed = /^allow\s+(\S+)/.exec(body);
    if (!parsed) {
      problems.push(
        `${name}:${i + 1}: malformed annotation, expected "-- migration-check: allow <rule> -- <reason>".`,
      );
      return;
    }
    const rule = parsed[1] ?? "";
    const tail = body.slice(parsed[0].length).trim();
    const reason = tail.startsWith("--") ? tail.slice(2).trim() : "";
    if (!isRule(rule))
      problems.push(
        `${name}:${i + 1}: unknown rule "${rule}" (use ${RULES.join(", ")}).`,
      );
    else if (reason === "")
      problems.push(`${name}:${i + 1}: annotation "${rule}" needs a reason.`);
    else byLine.set(i + 1, rule);
  });
  return { byLine, problems };
}

/** Splits one file into its top-level statements (on `;` in the masked text), with the annotations above each. */
function splitStatements(sql: string, byLine: Map<number, Rule>): Statement[] {
  const masked = mask(sql);
  const lines = sql.split("\n");
  const out: Statement[] = [];
  let start = 0;
  const flush = (end: number): void => {
    const raw = masked.slice(start, end);
    const lead = raw.length - raw.trimStart().length;
    const text = raw.trim().replace(/\s+/g, " ");
    if (text !== "") {
      const line = masked.slice(0, start + lead).split("\n").length;
      const allowed = new Set<Rule>();
      for (let l = line - 1; l >= 1; l--) {
        if (!/^\s*--/.test(lines[l - 1] ?? "")) break;
        const rule = byLine.get(l);
        if (rule) allowed.add(rule);
      }
      out.push({ text, line, allowed });
    }
    start = end + 1;
  };
  for (let i = 0; i < masked.length; i++) if (masked[i] === ";") flush(i);
  flush(masked.length);
  return out;
}

/** Rule 1: a non-concurrent index on a big table that this file did not create. */
function indexProblems(st: Statement, created: Set<string>): string[] {
  const index = CREATE_INDEX_RE.exec(st.text);
  if (!index || index[1] !== undefined) return [];
  const table = normalizeName(index[2] ?? "");
  if (
    !isBigTable(table) ||
    created.has(table) ||
    st.allowed.has("non-concurrent-index")
  )
    return [];
  return [
    `CREATE INDEX on "${table}" must use CONCURRENTLY (or annotate "non-concurrent-index" with a reason).`,
  ];
}

/** Rule 2: DROP TABLE, DROP COLUMN and RENAME without an annotation. */
function destructiveProblems(st: Statement): string[] {
  if (st.allowed.has("destructive")) return [];
  const problems: string[] = [];
  if (/^drop\s+table\b/i.test(st.text))
    problems.push('DROP TABLE needs a "destructive" annotation.');
  const alter = ALTER_TABLE_RE.exec(st.text);
  const body = alter ? st.text.slice(alter[0].length) : "";
  if (/\bdrop\s+column\b/i.test(body))
    problems.push('DROP COLUMN needs a "destructive" annotation.');
  if (/\brename\b/i.test(body))
    problems.push('RENAME needs a "destructive" annotation.');
  return problems;
}

/** Tables a top-level UPDATE, DELETE or TRUNCATE statement writes to. */
function writtenTables(text: string): string[] {
  const single = UPDATE_RE.exec(text) ?? DELETE_RE.exec(text);
  if (single) return [normalizeName(single[1] ?? "")];
  const trunc = TRUNCATE_RE.exec(text);
  if (!trunc) return [];
  const list = text
    .slice(trunc[0].length)
    .split(/\b(?:restart|continue|cascade|restrict)\b/i)[0];
  return (list ?? "")
    .split(",")
    .map((t) => t.trim().replace(/^only\s+/i, ""))
    .filter((t) => t !== "")
    .map(normalizeName);
}

/** Rule 3: a write to a guarded table without an annotation. */
function writeProblems(st: Statement): string[] {
  if (st.allowed.has("ledger-write")) return [];
  return writtenTables(st.text)
    .filter((t) => WRITE_GUARDED_TABLES.has(t))
    .map((t) => `write to "${t}" needs a "ledger-write" annotation.`);
}

/** Problems of one migration against rules 1 to 3 and the annotation syntax. */
export function findRuleProblems(name: string, sql: string): string[] {
  const { byLine, problems } = parseAnnotations(name, sql.split("\n"));
  const created = new Set<string>();
  for (const m of mask(sql).matchAll(CREATE_TABLE_RE))
    created.add(normalizeName(m[1] ?? ""));
  for (const st of splitStatements(sql, byLine)) {
    const found = [
      ...indexProblems(st, created),
      ...destructiveProblems(st),
      ...writeProblems(st),
    ];
    for (const p of found) problems.push(`${name}:${st.line}: ${p}`);
  }
  return problems;
}

/** Index of a migration file name (`0102_x.sql` gives 102); undefined when it does not start with 4 digits. */
function migrationIndex(name: string): number | undefined {
  const m = /^(\d{4})_/.exec(name);
  return m ? Number(m[1]) : undefined;
}

/** Tag of a migration file: its name without `.sql`. */
function tagOf(name: string): string {
  return name.replace(/\.sql$/, "");
}

/** Problems of the lock: a locked migration that changed or disappeared. */
export function findLockProblems(
  files: MigrationFile[],
  lock: MigrationLock,
): string[] {
  const problems: string[] = [];
  const byTag = new Map(files.map((f) => [tagOf(f.name), f.sql]));
  for (const [tag, hash] of Object.entries(lock)) {
    const sql = byTag.get(tag);
    if (sql === undefined)
      problems.push(`${tag}: locked migration is missing.`);
    else if (hashMigration(sql) !== hash)
      problems.push(
        `${tag}: a released migration changed (its hash differs from migrations.lock.json). Write a new migration instead.`,
      );
  }
  return problems;
}

/** Returns one message per problem found in the migrations; empty when they follow the rules. No file IO. */
export function findMigrationProblems(
  files: MigrationFile[],
  lock: MigrationLock,
): string[] {
  const problems = findLockProblems(files, lock);
  for (const f of files) {
    const idx = migrationIndex(f.name);
    if (idx !== undefined && idx > LAST_GRANDFATHERED)
      problems.push(...findRuleProblems(f.name, f.sql));
  }
  return problems;
}

/** The lock extended with the migrations it does not have yet; existing entries are never rewritten. Sorted by tag. */
export function addToLock(
  files: MigrationFile[],
  lock: MigrationLock,
): MigrationLock {
  const next: MigrationLock = { ...lock };
  for (const f of files) {
    const tag = tagOf(f.name);
    if (!(tag in next)) next[tag] = hashMigration(f.sql);
  }
  const tags = Object.keys(next).sort();
  return Object.fromEntries(tags.map((t) => [t, next[t] ?? ""]));
}

function isLock(value: unknown): value is MigrationLock {
  return (
    typeof value === "object" &&
    value !== null &&
    !Array.isArray(value) &&
    Object.values(value).every((v) => typeof v === "string")
  );
}

function main(): void {
  const files: MigrationFile[] = readdirSync(MIGRATIONS_DIR)
    .filter((n) => n.endsWith(".sql"))
    .sort()
    .map((name) => ({
      name,
      sql: readFileSync(resolve(MIGRATIONS_DIR, name), "utf8"),
    }));
  let lock: MigrationLock = {};
  try {
    const parsed: unknown = JSON.parse(readFileSync(LOCK_PATH, "utf8"));
    if (!isLock(parsed)) throw new Error("not a map of tag to hash");
    lock = parsed;
  } catch (err) {
    if (!process.argv.includes("--update")) {
      console.error(
        `check:migrations: cannot read ${LOCK_PATH}: ${String(err)}`,
      );
      process.exit(1);
    }
  }
  if (process.argv.includes("--update")) {
    const next = addToLock(files, lock);
    writeFileSync(LOCK_PATH, `${JSON.stringify(next, null, 2)}\n`);
    console.log(
      `check:migrations: lock has ${Object.keys(next).length} migrations (${Object.keys(next).length - Object.keys(lock).length} added).`,
    );
    return;
  }
  const problems = findMigrationProblems(files, lock);
  if (problems.length > 0) {
    console.error(`check:migrations: ${MIGRATIONS_DIR}`);
    for (const p of problems) console.error(`  - ${p}`);
    process.exit(1);
  }
  console.log(
    `check:migrations: ${files.length} migrations, ${Object.keys(lock).length} locked, rules ok above ${LAST_GRANDFATHERED}.`,
  );
}

if (process.argv[1] === fileURLToPath(import.meta.url)) main();
