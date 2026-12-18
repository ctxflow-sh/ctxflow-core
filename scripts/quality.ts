/**
 * Code-quality ratchet. Runs eslint (quality rules), jscpd (TypeScript and Go/SQL), knip, the excess-docs check and
 * `pnpm audit`, then compares the counts with `quality-baseline.json`.
 *
 * Usage: node scripts/quality.ts [--update | --ci]
 *   (none)   fail if any count increased or a new high/critical advisory appeared
 *   --update rewrite the baseline, only when nothing increased
 *   --ci     like (none), and also fail if the committed baseline is higher than actual
 */
import { spawnSync } from "node:child_process";
import {
  existsSync,
  mkdirSync,
  readFileSync,
  readdirSync,
  writeFileSync,
} from "node:fs";
import { join, relative } from "node:path";
import ts from "typescript";

const ROOTS = ["app", "server", "shared", "scripts"];
const EXCLUDED = [
  "server/semconv/generated.ts",
  "server/ingest/otlp.generated.d.ts",
  "server/db/migrations/",
  "app/src/components/ui/", // vendored shadcn-vue generator output
];
const BASELINE_FILE = "quality-baseline.json";
const OUT_DIR = ".quality";
const MAX_DOC_LINES = 15;

/** Counts keyed by `tool/rule`; advisory ids are tracked separately. */
interface Report {
  metrics: Record<string, number>;
  advisories: string[];
}

/** Goal per metric prefix, shown next to the deltas. */
const GOALS: ReadonlyArray<[string, string]> = [
  ["jscpd/duplicatedLinesPct", "< 3 %"],
  ["jscpd-go/duplicatedLinesPct", "< 3 %"],
  ["eslint/jsdoc/require-jsdoc", "0"],
  ["docs/excess", "0"],
  ["eslint/sonarjs/cognitive-complexity", "0"],
  ["eslint/sonarjs/", "0 (or justified suppression)"],
  ["eslint/unused-directive", "0"],
  ["knip/", "0"],
  ["audit/", "0"],
];

function goalFor(key: string): string {
  return GOALS.find(([prefix]) => key.startsWith(prefix))?.[1] ?? "0";
}

function run(cmd: string, args: string[]): string {
  const r = spawnSync(cmd, args, {
    encoding: "utf8",
    maxBuffer: 256 * 1024 * 1024,
  });
  if (r.error) throw r.error;
  return r.stdout;
}

function isExcluded(path: string): boolean {
  return EXCLUDED.some((e) => path === e || path.startsWith(e));
}

function sourceFiles(): string[] {
  const out: string[] = [];
  const walk = (dir: string): void => {
    for (const e of readdirSync(dir, { withFileTypes: true })) {
      const p = join(dir, e.name);
      const rel = relative(".", p);
      if (e.isDirectory()) {
        if (e.name !== "node_modules" && !isExcluded(rel + "/")) walk(p);
      } else if (/\.(ts|vue)$/.test(e.name) && !isExcluded(rel)) out.push(rel);
    }
  };
  ROOTS.forEach(walk);
  return out;
}

function bump(metrics: Record<string, number>, key: string, n = 1): void {
  metrics[key] = (metrics[key] ?? 0) + n;
}

interface EslintFile {
  messages: Array<{ ruleId: string | null; message: string }>;
}

function runEslint(metrics: Record<string, number>): void {
  const stdout = run("pnpm", [
    "exec",
    "eslint",
    "-c",
    "eslint.quality.config.mjs",
    ...ROOTS,
    "-f",
    "json",
  ]);
  for (const f of JSON.parse(stdout) as EslintFile[]) {
    for (const m of f.messages) {
      const unused =
        m.ruleId === null && m.message.startsWith("Unused eslint-disable");
      bump(
        metrics,
        unused
          ? "eslint/unused-directive"
          : `eslint/${m.ruleId ?? "parse-error"}`,
      );
    }
  }
}

interface JscpdReport {
  statistics: { total: { clones: number; percentage: number } };
}

/** Runs jscpd with `config` and records its clones and duplicated-lines percentage under `prefix`. */
function runJscpd(
  metrics: Record<string, number>,
  config: string,
  reportDir: string,
  prefix: string,
): void {
  run("pnpm", ["exec", "jscpd", "--config", config]);
  const r = JSON.parse(
    readFileSync(join(reportDir, "jscpd-report.json"), "utf8"),
  ) as JscpdReport;
  metrics[`${prefix}/clones`] = r.statistics.total.clones;
  metrics[`${prefix}/duplicatedLinesPct`] =
    Math.round(r.statistics.total.percentage * 100) / 100;
}

interface KnipReport {
  issues: Array<Record<string, unknown>>;
}

function runKnip(metrics: Record<string, number>): void {
  const r = JSON.parse(
    run("pnpm", ["exec", "knip", "--reporter", "json"]),
  ) as KnipReport;
  for (const issue of r.issues) {
    for (const [k, v] of Object.entries(issue)) {
      if (Array.isArray(v) && v.length > 0)
        bump(metrics, `knip/${k}`, v.length);
    }
  }
}

/** Counts functions, methods and classes whose JSDoc is long or longer than their body. */
function countExcessDocs(metrics: Record<string, number>): void {
  let count = 0;
  const lineOf = (sf: ts.SourceFile, pos: number): number =>
    sf.getLineAndCharacterOfPosition(pos).line;
  const bodyOf = (node: ts.Node): ts.Node | undefined => {
    if (ts.isFunctionLike(node))
      return (node as ts.FunctionLikeDeclaration).body;
    if (ts.isClassLike(node)) return node;
    return undefined;
  };
  const visit = (sf: ts.SourceFile, node: ts.Node): void => {
    let target: ts.Node | undefined;
    if (ts.isVariableStatement(node)) {
      const init = node.declarationList.declarations[0]?.initializer;
      if (init && ts.isFunctionLike(init)) target = init;
    } else if (ts.isFunctionLike(node) || ts.isClassLike(node)) target = node;
    const docs = ts.getJSDocCommentsAndTags(node).filter(ts.isJSDoc);
    const body = target && bodyOf(target);
    if (body && docs.length > 0) {
      const doc = docs[docs.length - 1] as ts.JSDoc;
      const docLines = lineOf(sf, doc.end) - lineOf(sf, doc.getStart(sf)) + 1;
      const bodyLines =
        lineOf(sf, body.end) - lineOf(sf, body.getStart(sf)) + 1;
      if (docLines > MAX_DOC_LINES || docLines > bodyLines) count++;
    }
    ts.forEachChild(node, (c) => visit(sf, c));
  };
  for (const file of sourceFiles()) {
    let text = readFileSync(file, "utf8");
    if (file.endsWith(".vue")) {
      text = [...text.matchAll(/<script[^>]*>([\s\S]*?)<\/script>/g)]
        .map((m) => m[1])
        .join("\n");
    }
    const sf = ts.createSourceFile(
      file,
      text,
      ts.ScriptTarget.Latest,
      true,
      ts.ScriptKind.TS,
    );
    visit(sf, sf);
  }
  metrics["docs/excess"] = count;
}

interface AuditReport {
  advisories: Record<
    string,
    { severity: string; github_advisory_id?: string; id: number }
  >;
}

function runAudit(report: Report): void {
  const r = JSON.parse(
    run("pnpm", ["audit", "--audit-level", "high", "--json"]),
  ) as AuditReport;
  const high = Object.values(r.advisories).filter(
    (a) => a.severity === "high" || a.severity === "critical",
  );
  report.metrics["audit/highOrCritical"] = high.length;
  report.advisories = high
    .map((a) => a.github_advisory_id ?? String(a.id))
    .sort();
}

function measure(): Report {
  mkdirSync(OUT_DIR, { recursive: true });
  const report: Report = { metrics: {}, advisories: [] };
  runEslint(report.metrics);
  runJscpd(report.metrics, ".jscpd.json", OUT_DIR, "jscpd");
  // The Go core: hand-written Go and SQL (queries). The Go clone groups are also counted by go/tools/quality.
  runJscpd(report.metrics, ".jscpd.go.json", join(OUT_DIR, "go"), "jscpd-go");
  runKnip(report.metrics);
  countExcessDocs(report.metrics);
  runAudit(report);
  return report;
}

function loadBaseline(): Report {
  try {
    return JSON.parse(readFileSync(BASELINE_FILE, "utf8")) as Report;
  } catch {
    return { metrics: {}, advisories: [] };
  }
}

function formatDelta(a: number, b: number): string {
  if (a === b) return "";
  const d = +(a - b).toFixed(2);
  return a > b ? `  +${d} UP` : `  ${d} down`;
}

interface Comparison {
  increased: string[];
  stale: string[];
}

function printAndCompare(base: Report, actual: Report): Comparison {
  const keys = [
    ...new Set([...Object.keys(base.metrics), ...Object.keys(actual.metrics)]),
  ].sort();
  const result: Comparison = { increased: [], stale: [] };
  console.log(
    "metric".padEnd(44),
    "base".padStart(7),
    "now".padStart(7),
    "  goal",
  );
  for (const k of keys) {
    const b = base.metrics[k] ?? 0;
    const a = actual.metrics[k] ?? 0;
    console.log(
      k.padEnd(44),
      String(b).padStart(7),
      String(a).padStart(7),
      ` ${goalFor(k)}${formatDelta(a, b)}`,
    );
    if (a > b) result.increased.push(k);
    if (a < b) result.stale.push(k);
  }
  return result;
}

function main(): void {
  const mode = process.argv[2];
  const actual = measure();
  const hasBaseline = existsSync(BASELINE_FILE);
  const base = loadBaseline();
  const { increased, stale } = printAndCompare(base, actual);
  const newAdvisories = actual.advisories.filter(
    (id) => !base.advisories.includes(id),
  );
  const fixedAdvisories = base.advisories.filter(
    (id) => !actual.advisories.includes(id),
  );

  if (increased.length > 0)
    console.error(`\nFAIL: increased: ${increased.join(", ")}`);
  if (newAdvisories.length > 0)
    console.error(
      `\nFAIL: new high/critical advisories: ${newAdvisories.join(", ")}`,
    );
  const failed = increased.length > 0 || newAdvisories.length > 0;

  if (mode === "--update") {
    // The very first run creates the baseline from scratch.
    if (failed && hasBaseline) process.exit(1);
    writeFileSync(BASELINE_FILE, JSON.stringify(actual, null, 2) + "\n");
    console.log(`\n${BASELINE_FILE} updated.`);
    return;
  }
  if (mode === "--ci" && (stale.length > 0 || fixedAdvisories.length > 0)) {
    console.error(
      `\nFAIL: baseline is higher than actual (${[...stale, ...fixedAdvisories].join(", ")}). Run pnpm quality:update.`,
    );
    process.exit(1);
  }
  if (failed) process.exit(1);
  console.log("\nquality: OK (no count increased)");
}

main();
