// Runs the integration test files listed in <server>/parity.toml against the native binary of the
// rewrite (CTXFLOW_IT_SERVER, default `go`): the parity gate. The tests are the TS ones, unchanged.
// Usage: pnpm test:parity                 the files of the manifest; fails if any test fails
//        pnpm test:parity --all           every integration file, prints a pass/fail table (no gate, for planning)
//        pnpm test:parity --file <path>   one integration file (`tests/integration/x.test.ts` or `x`)
import { spawnSync } from "node:child_process";
import {
  existsSync,
  mkdtempSync,
  readFileSync,
  readdirSync,
  rmSync,
} from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join, relative, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const root = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const SERVER = process.env.CTXFLOW_IT_SERVER ?? "go";
if (SERVER === "" || SERVER === "ts") {
  throw new Error("parity runs against a native server: CTXFLOW_IT_SERVER=go");
}
const MANIFEST = join(root, SERVER, "parity.toml");

/**
 * The `files = [ ... ]` array of the manifest, in the strict subset this runner accepts: `files = [`,
 * one `"path",` per line, `]`, blank lines and `#` comments. Any other line is an error, so a typo
 * never shrinks the gate silently. Every path must be an existing `tests/integration/*.test.ts`.
 */
function manifestFiles(): string[] {
  const files: string[] = [];
  let state: "before" | "inside" | "after" = "before";
  for (const raw of readFileSync(MANIFEST, "utf8").split("\n")) {
    const line = raw.trim();
    if (line === "" || line.startsWith("#")) continue;
    if (state === "before" && line === "files = [") state = "inside";
    else if (state === "inside" && line === "]") state = "after";
    else if (state === "inside" && /^"[^"]+",$/.test(line)) {
      files.push(line.slice(1, -2));
    } else throw new Error(`${MANIFEST}: unexpected line "${line}"`);
  }
  if (state !== "after") {
    throw new Error(`${MANIFEST}: no complete files = [ ... ]`);
  }
  files.forEach(checkManifestFile);
  if (new Set(files).size !== files.length) {
    throw new Error(`${MANIFEST}: duplicate file`);
  }
  return files;
}

/** Fails unless `file` is an existing `tests/integration/*.test.ts`. */
function checkManifestFile(file: string): void {
  const valid =
    dirname(file) === "tests/integration" &&
    file.endsWith(".test.ts") &&
    existsSync(join(root, file));
  if (!valid) {
    throw new Error(
      `${MANIFEST}: "${file}" is not an existing tests/integration/*.test.ts`,
    );
  }
}

/** Every integration test file, sorted. */
function allFiles(): string[] {
  return readdirSync(join(root, "tests/integration"))
    .filter((name) => name.endsWith(".test.ts"))
    .sort()
    .map((name) => `tests/integration/${name}`);
}

interface VitestJson {
  testResults: {
    name: string;
    status: string;
    message?: string;
    assertionResults: { status: string }[];
  }[];
}

/** Runs vitest on `files` against the native binary; returns the exit status and the JSON report. */
function runVitest(
  files: string[],
  extra: string[],
): { status: number; report?: VitestJson } {
  const dir = mkdtempSync(join(tmpdir(), "ctxflow-parity-"));
  const out = join(dir, "report.json");
  try {
    const result = spawnSync(
      process.execPath,
      [
        join(root, "node_modules/vitest/vitest.mjs"),
        "run",
        "--config",
        "vitest.integration.config.ts",
        "--reporter=default",
        "--reporter=json",
        `--outputFile.json=${out}`,
        ...extra,
        ...files,
      ],
      {
        cwd: root,
        stdio: "inherit",
        env: { ...process.env, CTXFLOW_IT_SERVER: SERVER },
      },
    );
    let report: VitestJson | undefined;
    try {
      report = JSON.parse(readFileSync(out, "utf8")) as VitestJson;
    } catch {
      report = undefined;
    }
    return { status: result.status ?? 1, report };
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
}

function runManifest(): number {
  const files = manifestFiles();
  console.log(`parity: ${files.length} files`);
  if (files.length === 0) return 0;
  const { status, report } = runVitest(files, []);
  // vitest filters by substring: the files that ran must be exactly the manifest.
  const ran = new Set(
    (report?.testResults ?? []).map((r) => relative(root, r.name)),
  );
  const wrong = files.some((f) => !ran.has(f)) || ran.size !== files.length;
  if (wrong) {
    console.error(
      `parity: the files that ran (${[...ran].join(", ")}) differ from the manifest`,
    );
    return 1;
  }
  return status;
}

function runAll(): number {
  const files = allFiles();
  // Many files fail at once against a server with only /health: fail fast instead of at 30 s.
  const { report } = runVitest(files, ["--testTimeout=5000"]);
  if (!report) {
    console.error("parity: no report written (global setup failed?)");
    return 1;
  }
  const byFile = new Map(
    report.testResults.map((r) => [relative(root, r.name), r]),
  );
  const rows = files.map((file) => {
    const r = byFile.get(file);
    const total = r?.assertionResults.length ?? 0;
    const passed =
      r?.assertionResults.filter((a) => a.status === "passed").length ?? 0;
    const ok = r !== undefined && r.status === "passed" && total > 0;
    return { file, ok, passed, total };
  });
  const width = Math.max(...rows.map((r) => r.file.length));
  console.log(`\nparity table (CTXFLOW_IT_SERVER=${SERVER})`);
  for (const r of rows) {
    console.log(
      `${r.ok ? "PASS" : "FAIL"}  ${r.file.padEnd(width)}  ${r.passed}/${r.total}`,
    );
  }
  const passing = rows.filter((r) => r.ok).length;
  console.log(`\n${passing}/${rows.length} files pass fully`);
  return 0;
}

/** Runs one file (no gate on its own: the exit status is vitest's). */
function runOne(name: string): number {
  const file = name.includes("/") ? name : `tests/integration/${name}`;
  const path = file.endsWith(".test.ts") ? file : `${file}.test.ts`;
  checkManifestFile(path);
  return runVitest([path], []).status;
}

const fileFlag = process.argv.indexOf("--file");
const fileArg = process.argv[fileFlag + 1];
if (fileFlag !== -1 && fileArg === undefined) {
  throw new Error("--file needs a path");
}
function main(): number {
  if (fileFlag !== -1 && fileArg !== undefined) return runOne(fileArg);
  return process.argv.includes("--all") ? runAll() : runManifest();
}

process.exit(main());
