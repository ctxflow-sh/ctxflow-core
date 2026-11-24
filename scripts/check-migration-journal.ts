// Fails when the `when` values of the drizzle journal are not strictly increasing in `idx` order.
// Why: the drizzle migrator applies a migration only if `last_applied.created_at < migration.when`. A new entry whose
// `when` is not above the previous one is silently skipped on every database that already applied the previous
// migration, while a fresh database (CI) applies it. Fix: set `when` above the previous entry in _journal.json
// (`drizzle-kit generate` uses Date.now(), which is below the hand-set values of 0035..0037).
// Usage: pnpm check:journal [path/to/_journal.json]
import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";

interface JournalEntry {
  idx: number;
  tag: string;
  when: number;
}

const DEFAULT_JOURNAL = resolve(
  dirname(fileURLToPath(import.meta.url)),
  "../server/db/migrations/meta/_journal.json",
);

/** Returns one message per entry whose `when` is not strictly above the previous entry's, in `idx` order. */
function findJournalViolations(entries: JournalEntry[]): string[] {
  const sorted = [...entries].sort((a, b) => a.idx - b.idx);
  const problems: string[] = [];
  for (let i = 1; i < sorted.length; i++) {
    const prev = sorted[i - 1]!;
    const cur = sorted[i]!;
    if (cur.when <= prev.when) {
      problems.push(
        `${cur.tag} (idx ${cur.idx}, when ${cur.when}) is not above ${prev.tag} (idx ${prev.idx}, when ${prev.when}). ` +
          `Set its "when" in _journal.json above ${prev.when}, otherwise databases that already applied ${prev.tag} skip it silently.`,
      );
    }
  }
  return problems;
}

const path = resolve(process.argv[2] ?? DEFAULT_JOURNAL);
const journal = JSON.parse(readFileSync(path, "utf8")) as {
  entries: JournalEntry[];
};
const problems = findJournalViolations(journal.entries);
if (problems.length > 0) {
  console.error(`check:journal: ${path}`);
  for (const p of problems) console.error(`  - ${p}`);
  process.exit(1);
}
console.log(
  `check:journal: ${journal.entries.length} entries, "when" strictly increasing.`,
);
