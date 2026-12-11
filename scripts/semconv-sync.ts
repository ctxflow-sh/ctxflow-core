// Copies the generated semantic-convention files and the SDK conformance golden from
// ctxflow-edge into server/semconv.
// Usage:
//   pnpm semconv:sync <ref>                        ref = tag, branch or SHA, read from GitHub
//   pnpm semconv:sync --local <path> [--ref <ref>] a local ctxflow-edge checkout or worktree; the files
//                                                  are read from git at <ref> (default HEAD), so the
//                                                  result is reproducible and the working tree is ignored
import { execFileSync } from "node:child_process";
import { mkdirSync, renameSync, writeFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const REPO = "ctxflow-sh/ctxflow-edge";
const SRC = "packages/semconv";
const OUT_DIR = resolve(
  dirname(fileURLToPath(import.meta.url)),
  "../server/semconv",
);
const MAX_BUFFER = 16 * 1024 * 1024;

const SOURCES = {
  ts: `${SRC}/generated/ts/semconv.ts`,
  schema: `${SRC}/src/ctxflow_semconv/schema/ctxflow-attributes.schema.json`,
  // The golden of the rag-turn scenario of the SDK conformance (sdk-spec section 7.6).
  ragTurnGolden: "conformance/scenarios/rag-turn.golden.json",
  // The golden of the pipeline scenario (steps, nested pipelines, an agent turn inside a step).
  pipelineGolden: "conformance/scenarios/pipeline.golden.json",
} as const;

function fail(message: string): never {
  console.error(`semconv:sync: ${message}`);
  process.exit(1);
}

/** Runs `gh api` and returns stdout; exits with a clear message on failure. */
function gh(endpoint: string, raw: boolean): string {
  const args = [
    "api",
    endpoint,
    ...(raw ? ["-H", "Accept: application/vnd.github.raw+json"] : []),
  ];
  try {
    return execFileSync("gh", args, {
      encoding: "utf8",
      stdio: ["ignore", "pipe", "pipe"],
      maxBuffer: MAX_BUFFER,
    });
  } catch (error) {
    if (error instanceof Error && "code" in error && error.code === "ENOENT") {
      fail("the GitHub CLI `gh` is not installed or not in PATH");
    }
    const stderr =
      error instanceof Error && "stderr" in error
        ? String(error.stderr).trim()
        : "";
    const detail =
      stderr || (error instanceof Error ? error.message : String(error));
    fail(`gh api ${endpoint} failed: ${detail}`);
  }
}

/** Resolves a ref of a local checkout to its commit sha. */
function localSha(path: string, ref: string): string {
  return git(path, ["rev-parse", "--verify", `${ref}^{commit}`]).trim();
}

/** Runs `git -C <path> ...` and returns stdout; exits with a clear message on failure. */
function git(path: string, args: readonly string[]): string {
  try {
    // eslint-disable-next-line sonarjs/no-os-command-from-path -- developer-run sync script: it uses the git of the developer's own PATH, like the gh call below
    return execFileSync("git", ["-C", path, ...args], {
      encoding: "utf8",
      stdio: ["ignore", "pipe", "pipe"],
      maxBuffer: MAX_BUFFER,
    });
  } catch (error) {
    const detail = error instanceof Error ? error.message : String(error);
    fail(`git ${args.join(" ")} failed in ${path}: ${detail}`);
  }
}

/** Resolves a ref of the GitHub repo to its commit sha. */
function remoteSha(ref: string): string {
  const commit = parseJson(
    "commit response",
    gh(`repos/${REPO}/commits/${encodeURIComponent(ref)}`, false),
  );
  return typeof commit.sha === "string" ? commit.sha : "";
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

function parseJson(label: string, text: string): Record<string, unknown> {
  let parsed: unknown;
  try {
    parsed = JSON.parse(text);
  } catch {
    fail(`${label} is not valid JSON`);
  }
  if (!isRecord(parsed)) fail(`${label} is not a JSON object`);
  return parsed;
}

const args = process.argv.slice(2);
const flagValue = (flag: string): string | undefined => {
  const i = args.indexOf(flag);
  if (i === -1) return undefined;
  const value = args[i + 1];
  if (value === undefined || value.startsWith("--")) {
    fail(`${flag} needs a value`);
  }
  return value;
};
const localPath = flagValue("--local");
const ref =
  localPath === undefined
    ? args.find((a) => !a.startsWith("--"))
    : (flagValue("--ref") ?? "HEAD");
if (!ref) {
  fail(
    "missing <ref>. Usage: pnpm semconv:sync <tag|branch|sha> | --local <path> [--ref <ref>]",
  );
}
// eslint-disable-next-line no-control-regex -- rejects control characters on purpose
if (/[\u0000-\u001f\u007f]/.test(ref)) fail("ref contains control characters");

const sha =
  localPath === undefined ? remoteSha(ref) : localSha(resolve(localPath), ref);
if (!/^[0-9a-f]{40}$/.test(sha)) fail("no valid 40-hex sha");

const fetchAt = (path: string): string =>
  localPath === undefined
    ? gh(`repos/${REPO}/contents/${path}?ref=${sha}`, true)
    : git(resolve(localPath), ["show", `${sha}:${path}`]);
const tsBody = fetchAt(SOURCES.ts);
const schemaBody = fetchAt(SOURCES.schema);
const ragTurnGoldenBody = fetchAt(SOURCES.ragTurnGolden);
const pipelineGoldenBody = fetchAt(SOURCES.pipelineGolden);

// Validate that the files agree on one semconv version.
const version = /SEMCONV_VERSION\s*=\s*"([^"]+)"/.exec(tsBody)?.[1];
if (!version) fail("SEMCONV_VERSION not found in semconv.ts");
const schema = parseJson("attributes.schema.json", schemaBody);
if (typeof schema.$id !== "string" || !schema.$id.includes(`:${version}:`)) {
  fail(
    `schema $id (${String(schema.$id)}) does not contain version ${version}`,
  );
}

if (
  !Array.isArray(
    parseJson("rag-turn.golden.json", ragTurnGoldenBody).resourceSpans,
  )
) {
  fail("rag-turn.golden.json has no resourceSpans");
}

if (
  !Array.isArray(
    parseJson("pipeline.golden.json", pipelineGoldenBody).resourceSpans,
  )
) {
  fail("pipeline.golden.json has no resourceSpans");
}

const header = `// Generated by ctxflow-edge (${sha}), do not edit; run pnpm semconv:sync\n\n`;
const files: readonly [string, string][] = [
  ["generated.ts", header + tsBody],
  ["attributes.schema.json", schemaBody],
  ["conformance/rag-turn.golden.json", ragTurnGoldenBody],
  ["conformance/pipeline.golden.json", pipelineGoldenBody],
  ["VERSION", `ref: ${ref}\nsha: ${sha}\nsemconv: ${version}\nrepo: ${REPO}\n`],
];

// Write everything to .tmp first, then rename; VERSION goes last.
mkdirSync(resolve(OUT_DIR, "conformance"), { recursive: true });
for (const [name, content] of files)
  writeFileSync(resolve(OUT_DIR, `${name}.tmp`), content);
for (const [name] of files) {
  renameSync(resolve(OUT_DIR, `${name}.tmp`), resolve(OUT_DIR, name));
  console.log(`wrote server/semconv/${name}`);
}
console.log(`synced ${ref} @ ${sha} (semconv ${version})`);
