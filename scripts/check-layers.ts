// Layering gate for server/ (see AGENTS.md). The layer rules (eslint.layers.mjs) exempt the files of
// scripts/layers-legacy.json while they are migrated. Fails when an entry does not exist, or when a
// file passes every layer rule without the exemption: a stale entry. The list can only shrink; its
// size is also a metric of the quality baseline (scripts/quality.ts), so it cannot grow either.
// Why: an exemption that outlives the code it covered would let the old violation come back.
// Usage: pnpm check:layers
import { ESLint } from "eslint";
import { existsSync, readFileSync } from "node:fs";
import { relative, resolve } from "node:path";
import { REPO_ROOT } from "./lib/load-contract.ts";

const LEGACY_FILE = "scripts/layers-legacy.json";

/** The files of the legacy list, as the repo-relative paths it holds. */
function readLegacy(): string[] {
  const parsed: unknown = JSON.parse(
    readFileSync(resolve(REPO_ROOT, LEGACY_FILE), "utf8"),
  );
  const files =
    typeof parsed === "object" && parsed !== null && "files" in parsed
      ? parsed.files
      : undefined;
  if (!Array.isArray(files) || !files.every((f) => typeof f === "string")) {
    console.error(`${LEGACY_FILE}: expected { "files": string[] }`);
    process.exit(1);
  }
  return files;
}

/** Lints `files` with the layer rules and no exemption; the number of problems of each, by repo-relative path. */
async function lintWithoutExemption(
  files: string[],
): Promise<Map<string, number>> {
  const eslint = new ESLint({
    cwd: REPO_ROOT,
    overrideConfigFile: resolve(REPO_ROOT, "eslint.layers.config.mjs"),
  });
  const results = await eslint.lintFiles(files);
  return new Map(
    results.map((r) => [relative(REPO_ROOT, r.filePath), r.messages.length]),
  );
}

const failures: string[] = [];
const legacy = readLegacy();
const sorted = [...new Set(legacy)].sort();
if (sorted.length !== legacy.length || sorted.some((f, i) => f !== legacy[i])) {
  failures.push(`${LEGACY_FILE}: entries must be unique and sorted`);
}

const existing = legacy.filter((file) => {
  if (
    !/^server\/.+\.(?:ts|mts|cts)$/.test(file) ||
    !existsSync(resolve(REPO_ROOT, file))
  ) {
    failures.push(`${file}: not a file of server/ (remove it from the list)`);
    return false;
  }
  return true;
});

const violations = await lintWithoutExemption(existing);
for (const file of existing) {
  if ((violations.get(file) ?? 0) === 0) {
    failures.push(
      `${file}: passes every layer rule, remove it from ${LEGACY_FILE}`,
    );
  }
}

if (failures.length > 0) {
  console.error(
    `layers: ${failures.length} problem(s)\n  ${failures.join("\n  ")}`,
  );
  process.exit(1);
}
console.log(
  `layers: OK (${legacy.length} legacy files; the list can only shrink)`,
);
