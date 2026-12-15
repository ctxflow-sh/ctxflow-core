// Route collision gate. Fails when a path of the API contract can also be served by a file route of
// `server/api/v1/**`. Nitro's router prefers a file route to the `/api/v1/**` catch-all that serves the
// contract, so the contract procedure would silently never run for those URLs.
// Why: a domain moves to the contract by deleting its h3 files; one left behind answers instead.
// Usage: pnpm check:routes
import { readdirSync } from "node:fs";
import { relative, resolve, sep } from "node:path";
import {
  contractEntries,
  loadContract,
  REPO_ROOT,
} from "./lib/load-contract.ts";

const API_DIR = resolve(REPO_ROOT, "server/api/v1");
const METHOD_SUFFIX = /\.(get|post|put|patch|delete|head|options)$/;

interface FileRoute {
  file: string;
  /** Lower-case HTTP method, or undefined for a file that answers every method. */
  method: string | undefined;
  /** Path segments under `/api/v1`; `*` stands for a parameter. */
  segments: string[];
}

/** Every `.ts` file under `dir`, recursively. */
function filesUnder(dir: string): string[] {
  return readdirSync(dir, { withFileTypes: true }).flatMap((entry) =>
    entry.isDirectory()
      ? filesUnder(resolve(dir, entry.name))
      : [resolve(dir, entry.name)],
  );
}

/** The route a Nitro file under `server/api/v1` registers; undefined for a catch-all (`[...all].ts`). */
function fileRoute(file: string): FileRoute | undefined {
  const parts = relative(API_DIR, file).replace(/\.ts$/, "").split(sep);
  if (parts.some((part) => part.startsWith("[..."))) return undefined;
  const last = parts.pop() ?? "";
  const method = METHOD_SUFFIX.exec(last)?.[1];
  const name = last.replace(METHOD_SUFFIX, "");
  if (name !== "index") parts.push(name);
  return {
    file: relative(REPO_ROOT, file),
    method,
    segments: parts.map((part) => (/^\[.+\]$/.test(part) ? "*" : part)),
  };
}

/** True when some URL matches both: same length, and each pair of segments equal or one a parameter. */
function overlaps(a: readonly string[], b: readonly string[]): boolean {
  return (
    a.length === b.length &&
    a.every((segment, i) => segment === b[i] || segment === "*" || b[i] === "*")
  );
}

const files = filesUnder(API_DIR)
  .filter((file) => file.endsWith(".ts"))
  .map(fileRoute)
  .filter((route): route is FileRoute => route !== undefined);
const clashes: string[] = [];
for (const { name, procedure } of contractEntries(await loadContract())) {
  const { method, path } = procedure["~orpc"].route;
  if (method === undefined || path === undefined) continue;
  const segments = path
    .split("/")
    .filter(Boolean)
    .map((part) => (/^\{.+\}$/.test(part) ? "*" : part));
  for (const route of files) {
    if (
      (route.method === undefined || route.method === method.toLowerCase()) &&
      overlaps(segments, route.segments)
    ) {
      clashes.push(`${name} (${method} ${path}) is shadowed by ${route.file}`);
    }
  }
}

if (clashes.length > 0) {
  console.error(
    `contract routes shadowed by server/api/v1 files (${clashes.length}):`,
  );
  for (const clash of clashes) console.error(`  ${clash}`);
  process.exit(1);
}
console.log(`no collisions: ${files.length} file routes checked`);
