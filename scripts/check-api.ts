// API client gate. Fails when a committed OpenAPI document (go/openapi.json, and the public one the command line is
// built from, go/internal/cli/openapi.public.json) is not the one the Go binary produces, or when the committed client
// (app/src/generated/api) is not what the generator makes of it. `api:generate` also fails when the command line cannot
// be built from the public document (two operations with one command, or one that takes the name of another command).
// Why: the web app is typed by the generated client and the command line reads the public document; a stale one hides
// a contract change until runtime.
// It regenerates them in place, so on a failure the working tree already holds the fix to commit.
// Usage: pnpm check:api   (fix: pnpm api:generate)
import { spawnSync } from "node:child_process";
import { readdirSync, readFileSync } from "node:fs";
import { dirname, relative, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const REPO_ROOT = resolve(dirname(fileURLToPath(import.meta.url)), "..");

const DOCUMENTS = ["go/openapi.json", "go/internal/cli/openapi.public.json"];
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

/** The generated client and the documents, keyed like {@link snapshot}. */
function generated(): Map<string, string> {
  const files = snapshot(CLIENT_DIR);
  for (const document of DOCUMENTS) {
    files.set(document, readFileSync(resolve(REPO_ROOT, document), "utf8"));
  }
  return files;
}

/** The files whose content differs between two snapshots, added or removed ones included. */
function changed(before: Map<string, string>, after: Map<string, string>) {
  return [...new Set([...before.keys(), ...after.keys()])]
    .filter((file) => before.get(file) !== after.get(file))
    .sort();
}

const before = generated();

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

const stale = changed(before, generated());
if (stale.length > 0) {
  console.error(
    `check:api: stale, now regenerated: commit it.\n  ${stale.join("\n  ")}`,
  );
  process.exit(1);
}
console.log(
  "check:api: the OpenAPI documents and the generated client are current",
);
