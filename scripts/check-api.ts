// API client gate. Fails when the committed OpenAPI document (go/openapi.json) is not the one the Go
// binary produces, or when the committed client (app/src/generated/api) is not what the generator makes of it.
// Why: the web app is typed by the generated client; a stale one hides a contract change until runtime.
// It regenerates both in place, so on a failure the working tree already holds the fix to commit.
// Usage: pnpm check:api   (fix: pnpm api:generate)
import { spawnSync } from "node:child_process";
import { readdirSync, readFileSync } from "node:fs";
import { dirname, relative, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const REPO_ROOT = resolve(dirname(fileURLToPath(import.meta.url)), "..");

const DOCUMENT = resolve(REPO_ROOT, "go/openapi.json");
const CLIENT_DIR = resolve(REPO_ROOT, "app/src/generated/api");

/** Every file under `dir`, recursively, keyed by its path relative to the repository. */
function snapshot(dir: string): Map<string, string> {
  const files = new Map<string, string>();
  const walk = (current: string): void => {
    for (const entry of readdirSync(current, { withFileTypes: true })) {
      const path = resolve(current, entry.name);
      if (entry.isDirectory()) walk(path);
      else files.set(relative(REPO_ROOT, path), readFileSync(path, "utf8"));
    }
  };
  walk(dir);
  return files;
}

/** The files whose content differs between two snapshots, added or removed ones included. */
function changed(before: Map<string, string>, after: Map<string, string>) {
  return [...new Set([...before.keys(), ...after.keys()])]
    .filter((file) => before.get(file) !== after.get(file))
    .sort();
}

const before = snapshot(CLIENT_DIR);
before.set(relative(REPO_ROOT, DOCUMENT), readFileSync(DOCUMENT, "utf8"));

// pnpm sets `npm_execpath` for the scripts it runs (a script or a binary); calling it avoids a lookup of `pnpm` in the PATH.
const pnpm = process.env.npm_execpath;
if (pnpm === undefined) {
  console.error("check:api: run it as `pnpm check:api`");
  process.exit(1);
}
const script = /\.[cm]?js$/.test(pnpm);
const run = spawnSync(
  script ? process.execPath : pnpm,
  script ? [pnpm, "api:generate"] : ["api:generate"],
  {
    cwd: REPO_ROOT,
    stdio: ["ignore", "ignore", "inherit"],
  },
);
if (run.status !== 0) {
  console.error("check:api: `pnpm api:generate` failed");
  process.exit(1);
}

const after = snapshot(CLIENT_DIR);
after.set(relative(REPO_ROOT, DOCUMENT), readFileSync(DOCUMENT, "utf8"));

const stale = changed(before, after);
if (stale.length > 0) {
  console.error(
    `check:api: stale, now regenerated: commit it.\n  ${stale.join("\n  ")}`,
  );
  process.exit(1);
}
console.log("check:api: go/openapi.json and the generated client are current");
