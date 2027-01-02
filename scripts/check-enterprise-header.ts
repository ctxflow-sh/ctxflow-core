// Enterprise header gate, over every tracked file whatever its language. The root LICENSE puts the content under any
// `ee/` directory and the files whose name contains `.ee.` under ee/LICENSE: each of them must hold the SPDX line in
// its first lines, and no other file may. So a file that cannot carry a comment (JSON, images) may not be enterprise
// code. The Go and TypeScript linters check the exact comment form; this covers the languages they do not read.
// Usage: pnpm check:enterprise-header
import { spawnSync } from "node:child_process";
import { existsSync, readFileSync } from "node:fs";
import {
  delimiter,
  dirname,
  isAbsolute,
  join,
  posix,
  resolve,
} from "node:path";
import { fileURLToPath } from "node:url";

const REPO_ROOT = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const SPDX = "SPDX-License-Identifier: LicenseRef-ctxflow-SUL";
const HEADER_LINES = 5;
const EXEMPT = new Set([
  // The license text itself.
  "ee/LICENSE",
  // A negative test case of the Go linter: a core file that carries the header on purpose.
  "go/tools/layers/testdata/src/ctxflow/internal/projects/mislabelled.go",
]);

// git is run by its absolute path, found on the PATH once.
const gitBin = (process.env.PATH ?? "")
  .split(delimiter)
  .map((dir) => join(dir, "git"))
  .find((file) => isAbsolute(file) && existsSync(file));
if (gitBin === undefined) {
  console.error("check:enterprise-header: git is not on the PATH");
  process.exit(1);
}
const git = spawnSync(gitBin, ["ls-files", "-z"], {
  cwd: REPO_ROOT,
  encoding: "utf8",
  maxBuffer: 64 * 1024 * 1024,
});
if (git.status !== 0) {
  console.error(`check:enterprise-header: git ls-files failed\n${git.stderr}`);
  process.exit(1);
}

const errors: string[] = [];
for (const path of git.stdout.split("\0")) {
  if (path === "" || EXEMPT.has(path)) continue;
  const enterprise =
    path.split("/").slice(0, -1).includes("ee") ||
    posix.basename(path).includes(".ee.");
  const header = readFileSync(resolve(REPO_ROOT, path), "utf8")
    .split("\n", HEADER_LINES)
    .some((line) => line.includes(SPDX));
  if (enterprise && !header) errors.push(`missing header: ${path}`);
  if (!enterprise && header) errors.push(`header on a core file: ${path}`);
}

if (errors.length > 0) {
  console.error(
    `check:enterprise-header: files under an ee/ directory or named *.ee.* must have "${SPDX}" in their first ` +
      `${HEADER_LINES} lines, and no other file may.\n${errors.join("\n")}`,
  );
  process.exit(1);
}
