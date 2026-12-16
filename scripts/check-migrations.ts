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
    .replace(/\r\n/g, "\n")
    .split("\n")
    .filter((l) => !/^\s*--/.test(l) || /-->\s*statement-breakpoint/.test(l));
  return createHash("sha256").update(kept.join("\n")).digest("hex");
}

/** Raised when the masker cannot tell where a string, comment or identifier ends: the file is then reported, not skipped. */
class ParseError extends Error {}

/** End offset of the string literal that starts at `i`; `''` is an escaped quote, and `\` too in an `E'...'` string. */
function stringEnd(sql: string, i: number): number {
  const prev = sql[i - 1];
  const escapes =
    (prev === "e" || prev === "E") && !/\w/.test(sql[i - 2] ?? "");
  let j = i + 1;
  while (j < sql.length) {
    const c = sql[j];
    if (escapes && c === "\\") j += 2;
    else if (c !== "'") j++;
    else if (sql[j + 1] === "'") j += 2;
    else return j + 1;
  }
  throw new ParseError("unterminated string literal");
}

/** End offset of the quoted identifier that starts at `i`; `""` is an escaped quote. */
function quotedEnd(sql: string, i: number): number {
  let j = i + 1;
  while (j < sql.length) {
    if (sql[j] !== '"') j++;
    else if (sql[j + 1] === '"') j += 2;
    else return j + 1;
  }
  throw new ParseError("unterminated quoted identifier");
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
    if (end === -1) throw new ParseError("unterminated block comment");
    return end + 2;
  }
  if (sql[i] === "'") return stringEnd(sql, i);
  const tag = /^\$(?:[A-Za-z_]\w*)?\$/.exec(rest)?.[0];
  if (tag === undefined) return undefined;
  const end = sql.indexOf(tag, i + tag.length);
  if (end === -1) throw new ParseError(`unterminated dollar quote ${tag}`);
  return end + tag.length;
}

/**
 * Replaces comments, string literals and dollar-quoted bodies with spaces (newlines kept), so keywords are matched on
 * real top-level SQL only and offsets still map to the source. Quoted identifiers are kept. Throws ParseError when a
 * construct is not closed (fail closed: a file that cannot be read is a problem, never a pass).
 */
function mask(sql: string, commentLines: Set<number>): string {
  let out = "";
  let i = 0;
  let line = 1;
  while (i < sql.length) {
    if (sql[i] === '"') {
      const to = quotedEnd(sql, i);
      out += sql.slice(i, to);
      line += sql.slice(i, to).split("\n").length - 1;
      i = to;
      continue;
    }
    const end = blankableEnd(sql, i);
    const to = end ?? i + 1;
    const chunk = sql.slice(i, to);
    if (chunk.startsWith("--")) commentLines.add(line);
    line += chunk.split("\n").length - 1;
    out += end === undefined ? chunk : chunk.replace(/[^\n]/g, " ");
    i = to;
  }
  return out;
}

const IDENT = String.raw`(?:"(?:[^"]|"")+"|[A-Za-z_]\w*)`;
const QNAME = String.raw`${IDENT}(?:\s*\.\s*${IDENT})?`;

/** `"public"."span"` to `span`; `drizzle.__drizzle_migrations` to `drizzle.__drizzle_migrations`. */
function normalizeName(raw: string): string {
  const parts = raw
    .split(".")
    .map((p) => p.trim())
    .map((p) =>
      p.startsWith('"') ? p.slice(1, -1).replace(/""/g, '"') : p.toLowerCase(),
    );
  const name = parts[parts.length - 1] ?? "";
  const schema = parts[0] ?? "";
  if (parts.length < 2 || schema === "public") return name;
  return `${schema}.${name}`;
}

function isBigTable(table: string): boolean {
  return BIG_TABLES.has(table) || table.startsWith("span_");
}

// A plain CREATE TABLE only: with IF NOT EXISTS the table may already exist (and be big).
const CREATE_TABLE_RE = new RegExp(
  String.raw`\bcreate\s+(?:(?:global\s+|local\s+)?(?:temp|temporary)\s+|unlogged\s+)?table\s+(?!if\s+not\s+exists\b)(${QNAME})`,
  "gi",
);
const CREATE_INDEX_RE = new RegExp(
  String.raw`^create\s+(?:unique\s+)?index\s+(concurrently\s+)?(?:if\s+not\s+exists\s+)?(?:${IDENT}\s+)?on\s+(?:only\s+)?(${QNAME})`,
  "i",
);
const ALTER_TABLE_RE = new RegExp(
  String.raw`^alter\s+table\s+(?:if\s+exists\s+)?(?:only\s+)?(${QNAME})`,
  "i",
);
const ADD_KEY_RE = new RegExp(
  String.raw`\badd\s+(?:constraint\s+${IDENT}\s+)?(?:unique|primary\s+key)\b`,
  "i",
);
const DROP_COLUMN_RE =
  /\bdrop\s+(?!(?:constraint|default|not|expression|identity)\b)\S/i;
const UPDATE_RE = new RegExp(
  String.raw`\bupdate\s+(?:only\s+)?(${QNAME})`,
  "gi",
);
const DELETE_RE = new RegExp(
  String.raw`\bdelete\s+from\s+(?:only\s+)?(${QNAME})`,
  "gi",
);
const INSERT_RE = new RegExp(String.raw`\binsert\s+into\s+(${QNAME})`, "gi");
const TRUNCATE_RE = /^truncate\s+(?:table\s+)?/i;
const ANNOTATION_RE = /^\s*--\s*migration-check:(.*)$/;

interface Statement {
  text: string;
  /** 1-based line of its first token. */
  line: number;
  /** Rules waived by the annotations directly above it, with the line of each annotation. */
  allowed: Map<Rule, number>;
}

/** A broken rule in one statement; `rule` is the annotation that would waive it. */
interface Violation {
  rule: Rule;
  message: string;
}

/** Parses the annotations of a file; returns the rule per annotation line (1-based) and the format problems. */
function parseAnnotations(
  name: string,
  lines: string[],
  commentLines: Set<number>,
): {
  byLine: Map<number, Rule>;
  annotationLines: Set<number>;
  problems: string[];
} {
  const byLine = new Map<number, Rule>();
  const annotationLines = new Set<number>();
  const problems: string[] = [];
  lines.forEach((l, i) => {
    const m = commentLines.has(i + 1) ? ANNOTATION_RE.exec(l) : null;
    if (!m) return;
    annotationLines.add(i + 1);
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
  return { byLine, annotationLines, problems };
}

/** The annotations in the unbroken run of annotation lines right above `line`. */
function annotationsAbove(
  line: number,
  annotationLines: Set<number>,
  byLine: Map<number, Rule>,
): Map<Rule, number> {
  const allowed = new Map<Rule, number>();
  for (let l = line - 1; annotationLines.has(l); l--) {
    const rule = byLine.get(l);
    if (rule) allowed.set(rule, l);
  }
  return allowed;
}

/**
 * Splits one file into its top-level statements (on `;` in the masked text). An annotation covers only the first
 * statement that starts on the line below it.
 */
function splitStatements(
  masked: string,
  annotationLines: Set<number>,
  byLine: Map<number, Rule>,
): Statement[] {
  const out: Statement[] = [];
  let start = 0;
  let prevLine = 0;
  const flush = (end: number): void => {
    const raw = masked.slice(start, end);
    const lead = raw.length - raw.trimStart().length;
    const text = raw.trim().replace(/\s+/g, " ");
    if (text !== "") {
      const line = masked.slice(0, start + lead).split("\n").length;
      const allowed =
        line === prevLine
          ? new Map<Rule, number>()
          : annotationsAbove(line, annotationLines, byLine);
      out.push({ text, line, allowed });
      prevLine = line;
    }
    start = end + 1;
  };
  for (let i = 0; i < masked.length; i++) if (masked[i] === ";") flush(i);
  flush(masked.length);
  return out;
}

/** True for one ALTER TABLE action that adds a UNIQUE / PRIMARY KEY constraint (or column) without `USING INDEX`. */
function buildsBlockingIndex(action: string): boolean {
  if (/\busing\s+index\b/i.test(action)) return false;
  if (ADD_KEY_RE.test(action)) return true;
  const newColumn =
    /^\s*add\s+(?!constraint\b|unique\b|primary\b|foreign\b|check\b|exclude\b)/i;
  return newColumn.test(action) && /\b(?:unique|primary\s+key)\b/i.test(action);
}

/** Rule 1: a non-concurrent index (or a UNIQUE / PRIMARY KEY constraint that builds one) on a big table. */
function indexViolations(st: Statement, created: Set<string>): Violation[] {
  const rule = "non-concurrent-index";
  const index = CREATE_INDEX_RE.exec(st.text);
  const alter = ALTER_TABLE_RE.exec(st.text);
  const table = normalizeName((index?.[2] ?? alter?.[1]) || "");
  if (table === "" || !isBigTable(table) || created.has(table)) return [];
  if (index && index[1] === undefined)
    return [
      {
        rule,
        message: `CREATE INDEX on "${table}" must use CONCURRENTLY (or annotate "${rule}" with a reason).`,
      },
    ];
  const body = alter ? st.text.slice(alter[0].length) : "";
  if (body.split(",").some(buildsBlockingIndex))
    return [
      {
        rule,
        message: `ADD UNIQUE / PRIMARY KEY (also on a new column) on "${table}" builds a blocking index: create the index CONCURRENTLY first and add the constraint USING INDEX (or annotate "${rule}" with a reason).`,
      },
    ];
  return [];
}

/** Rule 2: DROP TABLE, DROP COLUMN (with or without the word COLUMN) and RENAME. */
function destructiveViolations(st: Statement): Violation[] {
  const rule = "destructive";
  const out: Violation[] = [];
  if (/^drop\s+table\b/i.test(st.text))
    out.push({ rule, message: 'DROP TABLE needs a "destructive" annotation.' });
  const alter = ALTER_TABLE_RE.exec(st.text);
  const body = alter ? st.text.slice(alter[0].length) : "";
  if (DROP_COLUMN_RE.test(body))
    out.push({
      rule,
      message: 'DROP COLUMN needs a "destructive" annotation.',
    });
  if (/\brename\b(?!\s+constraint\b)/i.test(body))
    out.push({ rule, message: 'RENAME needs a "destructive" annotation.' });
  return out;
}

/** Tables a top-level statement writes to; a statement that starts with WITH is scanned whole (writing CTEs). */
function writtenTables(text: string): string[] {
  const tables: string[] = [];
  const truncate = TRUNCATE_RE.exec(text);
  if (truncate) {
    const list = text
      .slice(truncate[0].length)
      .split(/\b(?:restart|continue|cascade|restrict)\b/i)[0];
    for (const t of (list ?? "").split(","))
      tables.push(t.trim().replace(/^only\s+/i, ""));
  }
  const upsert = /\bdo\s+update\b/i.test(text);
  const scanAll = /^with\b/i.test(text);
  for (const re of [UPDATE_RE, DELETE_RE, INSERT_RE])
    for (const m of text.matchAll(re)) {
      const isInsert = re === INSERT_RE;
      if ((scanAll || m.index === 0) && (!isInsert || upsert))
        tables.push(m[1] ?? "");
    }
  return tables.filter((t) => t !== "").map(normalizeName);
}

/** Rule 3: a write to a guarded table. */
function writeViolations(st: Statement): Violation[] {
  return writtenTables(st.text)
    .filter((t) => WRITE_GUARDED_TABLES.has(t))
    .map((t) => ({
      rule: "ledger-write",
      message: `write to "${t}" needs a "ledger-write" annotation.`,
    }));
}

/** The statements the applier (`scripts/db-migrate.ts`, `classify`) accepts in a CONCURRENTLY migration: change both together. */
const CONCURRENT_FILE_STATEMENT_RES = [
  /^create\s+(?:unique\s+)?index\s+concurrently\b/i,
  /^drop\s+index\s+concurrently\b/i,
  /^reindex\b.*\bconcurrently\b/i,
  /^alter\s+table\b.*\badd\s+constraint\b.*\busing\s+index\b/i,
];

/**
 * A migration that contains CONCURRENTLY runs without a transaction, so it may hold only the index statements.
 * No annotation waives this.
 */
function concurrentFileProblems(
  name: string,
  masked: string,
  statements: Statement[],
): string[] {
  if (!/\bconcurrently\b/i.test(masked)) return [];
  return statements
    .filter(
      (st) => !CONCURRENT_FILE_STATEMENT_RES.some((re) => re.test(st.text)),
    )
    .map(
      (st) =>
        `${name}:${st.line}: a migration with CONCURRENTLY runs outside a transaction and may hold only CREATE INDEX CONCURRENTLY, DROP INDEX CONCURRENTLY, REINDEX CONCURRENTLY and ADD CONSTRAINT ... USING INDEX; move this statement to its own migration.`,
    );
}

/** Problems of one migration against rules 1 to 3 and the annotation syntax (CRLF is read as LF). */
export function findRuleProblems(name: string, source: string): string[] {
  const sql = source.replace(/\r\n/g, "\n");
  const commentLines = new Set<number>();
  let masked: string;
  try {
    masked = mask(sql, commentLines);
  } catch (err) {
    const why = err instanceof ParseError ? err.message : String(err);
    return [`${name}: cannot parse the file (${why}).`];
  }
  const { byLine, annotationLines, problems } = parseAnnotations(
    name,
    sql.split("\n"),
    commentLines,
  );
  const created = new Set<string>();
  for (const m of masked.matchAll(CREATE_TABLE_RE))
    created.add(normalizeName(m[1] ?? ""));
  const used = new Set<number>();
  const statements = splitStatements(masked, annotationLines, byLine);
  problems.push(...concurrentFileProblems(name, masked, statements));
  for (const st of statements) {
    const found = [
      ...indexViolations(st, created),
      ...destructiveViolations(st),
      ...writeViolations(st),
    ];
    for (const v of found) {
      const at = st.allowed.get(v.rule);
      if (at === undefined) problems.push(`${name}:${st.line}: ${v.message}`);
      else used.add(at);
    }
  }
  for (const [line, rule] of byLine)
    if (!used.has(line))
      problems.push(
        `${name}:${line}: unused annotation "${rule}": it must be the line directly above the statement that needs it.`,
      );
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
