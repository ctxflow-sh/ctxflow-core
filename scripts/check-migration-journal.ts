// Fails when the drizzle journal would make the migrator skip a migration.
// Why: the migrator walks `entries` in ARRAY order and applies a migration only if `last_applied.created_at < when`.
// A new entry whose `when` is not above the previous one is silently skipped on every database that already applied
// the previous migration, while a fresh database (CI) applies it. Fix: set `when` above the previous entry in
// _journal.json (`drizzle-kit generate` uses Date.now(), which is below the hand-set values of 0035..0037).
// Also checked: `entries[i].idx === i`, no duplicate idx or tag, `when` a safe integer.
// Usage: pnpm check:journal [path/to/_journal.json]
import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const DEFAULT_JOURNAL = resolve(
  dirname(fileURLToPath(import.meta.url)),
  "../server/db/migrations/meta/_journal.json",
);

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

/** Returns one message per problem found in the journal; empty when it is sound. Accepts any parsed JSON. */
function findJournalProblems(journal: unknown): string[] {
  if (!isRecord(journal) || !Array.isArray(journal.entries))
    return ['"entries" is not an array.'];
  const problems: string[] = [];
  const tags = new Set<string>();
  let prev: { tag: string; when: number } | undefined;
  journal.entries.forEach((raw: unknown, i: number) => {
    const e = isRecord(raw) ? raw : {};
    const tag = typeof e.tag === "string" ? e.tag : `#${i}`;
    if (typeof e.tag !== "string")
      problems.push(`entry ${i} has no string "tag".`);
    else if (tags.has(tag)) problems.push(`${tag}: duplicate tag.`);
    else tags.add(tag);
    if (e.idx !== i)
      problems.push(
        `${tag}: "idx" is ${String(e.idx)}, expected ${i} (its position in the array; a repeated idx shows up here too).`,
      );
    if (typeof e.when !== "number" || !Number.isSafeInteger(e.when)) {
      problems.push(`${tag}: "when" is not a safe integer.`);
      return; // keep comparing against the last valid entry
    }
    if (prev && e.when <= prev.when)
      problems.push(
        `${tag} (when ${e.when}) is not above ${prev.tag} (when ${prev.when}). ` +
          `Set its "when" in _journal.json above ${prev.when}, otherwise databases that already applied ${prev.tag} skip it silently.`,
      );
    prev = { tag, when: e.when };
  });
  return problems;
}

const path = resolve(process.argv[2] ?? DEFAULT_JOURNAL);
let parsed: unknown;
try {
  parsed = JSON.parse(readFileSync(path, "utf8"));
} catch (err) {
  console.error(`check:journal: cannot read ${path}: ${String(err)}`);
  process.exit(1);
}
const problems = findJournalProblems(parsed);
if (problems.length > 0) {
  console.error(`check:journal: ${path}`);
  for (const p of problems) console.error(`  - ${p}`);
  process.exit(1);
}
const count =
  isRecord(parsed) && Array.isArray(parsed.entries) ? parsed.entries.length : 0;
console.log(
  `check:journal: ${count} entries, "when" strictly increasing in array order.`,
);
