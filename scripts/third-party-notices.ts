// Generates the third-party notices of the self-hosted image from the finished `pnpm build`.
// Why: Nitro traces ~60 npm packages into .output/server/node_modules without their LICENSE files, and the bundler
// strips licence comments from inlined code, so the image would carry third-party code with no notice.
// Package set (union): (1) packages with code in .output/server/node_modules, (2) packages inlined into the server
// chunks (read from the server source maps), (3) the runtime `dependencies` of package.json and their own
// `dependencies`, which covers the client bundle (it has no source maps); nitropack is not expanded (build tooling).
// Licence texts come from the installed packages (node_modules/.pnpm). The build fails on an unknown or copyleft licence, and on a package with no licence file unless its licence needs no text or has a fallback in licenses/.
// Static texts (fonts, shadcn, Apache-2.0 for the copied proto) are read from licenses/.
// Usage: node scripts/third-party-notices.ts [out-file]   (default .output/THIRD_PARTY_NOTICES.txt)
import { createHash } from "node:crypto";
import {
  existsSync,
  mkdirSync,
  realpathSync,
  readFileSync,
  readdirSync,
  statSync,
  writeFileSync,
} from "node:fs";
import { dirname, join, resolve } from "node:path";

const ROOT = process.cwd();
const OUTPUT = join(ROOT, ".output");
const NOT_EXPANDED = new Set(["nitropack"]);
// Build tools that never reach the output (their licences, e.g. MPL-2.0 lightningcss, are not obligations of the image).
const BUILD_ONLY = new Set(["@tailwindcss/vite"]);
const LICENSE_FILE = /^(licen[sc]e|copying|notice)([-_.].*)?$/i;
// Licences that need no text with the code (public domain dedications and no-attribution licences).
const NO_TEXT_NEEDED = new Set(["Unlicense", "0BSD", "MIT-0", "CC0-1.0"]);
const FORBIDDEN_AT_RUNTIME = /(^|[^A-Z])(A?GPL|LGPL|SSPL)/i;
// Packages without a licence file whose standard text we carry in licenses/.
const FALLBACK_TEXT = new Map([["Apache-2.0", "Apache-2.0.txt"]]);
// The same for one package, by `name@major`, when its licence text carries its own copyright line.
// `@vue/devtools-api@6`: the text of the vuejs/devtools-v6 repository LICENSE at tag v6.6.4.
// `@cfworker/json-schema@4`: the text of the cfworker/cfworker repository LICENSE.md.
const FALLBACK_BY_PACKAGE = new Map([
  ["@vue/devtools-api@6", "MIT-vue-devtools-api.txt"],
  ["@cfworker/json-schema@4", "MIT-cfworker-json-schema.txt"],
]);

const byCodePoint = (a: string, b: string): number => {
  if (a === b) return 0;
  return a < b ? -1 : 1;
};

interface Pkg {
  name: string;
  version: string;
  license: string;
  dir: string;
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

function readJson(file: string): Record<string, unknown> {
  const parsed: unknown = JSON.parse(readFileSync(file, "utf8"));
  if (!isRecord(parsed)) throw new Error(`${file}: not a JSON object`);
  return parsed;
}

/** Installed package directories by name, from the pnpm virtual store. */
function indexStore(): Map<string, string[]> {
  const store = join(ROOT, "node_modules/.pnpm");
  const index = new Map<string, string[]>();
  for (const entry of readdirSync(store)) {
    const modules = join(store, entry, "node_modules");
    if (!existsSync(modules)) continue;
    for (const first of readdirSync(modules)) {
      const names = first.startsWith("@")
        ? readdirSync(join(modules, first)).map((n) => `${first}/${n}`)
        : [first];
      for (const name of names) {
        const dir = join(modules, name);
        if (!existsSync(join(dir, "package.json"))) continue;
        index.set(name, [...(index.get(name) ?? []), dir]);
      }
    }
  }
  return index;
}

/** Directories of the packages that have code in the traced server node_modules (not metadata-only stubs). */
function tracedNames(): Set<string> {
  const base = join(OUTPUT, "server/node_modules");
  const names = new Set<string>();
  for (const first of readdirSync(base)) {
    const names1 = first.startsWith("@")
      ? readdirSync(join(base, first)).map((n) => `${first}/${n}`)
      : [first];
    for (const name of names1) {
      const dir = join(base, name);
      if (name.startsWith(".") || !statSync(dir).isDirectory()) continue;
      if (readdirSync(dir).some((f) => f !== "package.json")) names.add(name);
    }
  }
  return names;
}

/** Package name of a source-map path that goes through node_modules (not .pnpm or .cache), if any. */
function packageOfSource(source: string): string | undefined {
  const at = source.lastIndexOf("node_modules/");
  if (at < 0) return undefined;
  const [first, second] = source.slice(at + 13).split("/");
  if (first === undefined || first.startsWith(".")) return undefined;
  return first.startsWith("@") ? `${first}/${second}` : first;
}

function mapFiles(dir: string): string[] {
  return readdirSync(dir, { withFileTypes: true }).flatMap((entry) => {
    const file = join(dir, entry.name);
    if (entry.isDirectory()) return mapFiles(file);
    return entry.name.endsWith(".map") ? [file] : [];
  });
}

/** Package names inlined into the server chunks, from the source maps. */
function inlinedNames(): Set<string> {
  const names = new Set<string>();
  for (const file of mapFiles(OUTPUT)) {
    const { sources } = readJson(file);
    for (const source of Array.isArray(sources) ? sources : []) {
      const name =
        typeof source === "string" ? packageOfSource(source) : undefined;
      if (name !== undefined) names.add(name);
    }
  }
  return names;
}

function dependencyNames(pkgFile: string): string[] {
  const deps = readJson(pkgFile).dependencies;
  return isRecord(deps) ? Object.keys(deps) : [];
}

/** Direct runtime dependencies and their own dependencies (client bundle); nitropack is not expanded. */
function runtimeNames(store: Map<string, string[]>): Set<string> {
  const names = new Set<string>();
  const visit = (name: string): void => {
    if (names.has(name) || BUILD_ONLY.has(name) || name.startsWith("@types/"))
      return;
    names.add(name);
    if (NOT_EXPANDED.has(name)) return;
    for (const dir of store.get(name) ?? []) {
      for (const dep of dependencyNames(join(dir, "package.json"))) visit(dep);
    }
  };
  for (const name of dependencyNames(join(ROOT, "package.json"))) visit(name);
  return names;
}

function licenseOf(manifest: Record<string, unknown>): string {
  const { license } = manifest;
  if (typeof license === "string") return license;
  if (isRecord(license) && typeof license.type === "string")
    return license.type;
  return "UNKNOWN";
}

function collect(): Pkg[] {
  const store = indexStore();
  const names = new Set([
    ...tracedNames(),
    ...inlinedNames(),
    ...runtimeNames(store),
  ]);
  const pkgs: Pkg[] = [];
  for (const name of [...names].sort(byCodePoint)) {
    const dirs = store.get(name);
    if (!dirs)
      throw new Error(
        `${name}: used by the build output or the runtime dependencies but not found in node_modules/.pnpm`,
      );
    for (const dir of new Set(dirs.map((d) => realpathSync(d)))) {
      const manifest = readJson(join(dir, "package.json"));
      const version =
        typeof manifest.version === "string" ? manifest.version : "?";
      if (pkgs.some((p) => p.name === name && p.version === version)) continue;
      pkgs.push({ name, version, license: licenseOf(manifest), dir });
    }
  }
  return pkgs.sort(
    (a, b) => byCodePoint(a.name, b.name) || byCodePoint(a.version, b.version),
  );
}

/** Licence files of the package; empty when it publishes none (reported by the caller). */
function licenseText(pkg: Pkg): string {
  const files = readdirSync(pkg.dir)
    .filter((f) => LICENSE_FILE.test(f))
    .sort(byCodePoint);
  return files
    .map((f) => readFileSync(join(pkg.dir, f), "utf8").trim())
    .join("\n\n");
}

function section(title: string, body: string): string {
  return `${"=".repeat(78)}\n${title}\n${"=".repeat(78)}\n\n${body.trim()}\n`;
}

function staticText(file: string): string {
  return readFileSync(join(ROOT, "licenses", file), "utf8").trim();
}

function groupKey(pkgs: Pkg[]): string {
  const first = pkgs[0];
  return first ? `${first.name}@${first.version}` : "";
}

/** Notice text of a package; fails the build when a licence that needs a text has none. */
function noticeText(pkg: Pkg): string {
  const label = `${pkg.name}@${pkg.version} (${pkg.license})`;
  if (pkg.license === "UNKNOWN")
    throw new Error(`${label}: no licence declared in package.json`);
  if (FORBIDDEN_AT_RUNTIME.test(pkg.license))
    throw new Error(`${label}: copyleft licence in a runtime package`);
  const text = licenseText(pkg);
  if (text !== "") return text;
  const fallback =
    FALLBACK_BY_PACKAGE.get(`${pkg.name}@${pkg.version.split(".")[0]}`) ??
    FALLBACK_TEXT.get(pkg.license);
  if (fallback !== undefined)
    return `No licence file is published in this package. Declared licence: ${pkg.license}.\n\n${staticText(fallback)}`;
  if (NO_TEXT_NEEDED.has(pkg.license))
    return `No licence file is published in this package. Declared licence: ${pkg.license}.`;
  throw new Error(
    `${label}: no licence file found; add a fallback text in licenses/ and FALLBACK_TEXT`,
  );
}

function render(pkgs: Pkg[]): string {
  const byText = new Map<string, { text: string; pkgs: Pkg[] }>();
  for (const pkg of pkgs) {
    const text = noticeText(pkg);
    const key = createHash("sha256").update(text).digest("hex");
    const group = byText.get(key) ?? { text, pkgs: [] };
    group.pkgs.push(pkg);
    byText.set(key, group);
  }
  const groups = [...byText.values()].sort((a, b) =>
    byCodePoint(groupKey(a.pkgs), groupKey(b.pkgs)),
  );
  const parts: string[] = [
    section(
      "ctxflow-core: third-party notices",
      `ctxflow-core includes the third-party software listed below. Each component is
licensed under its own terms, which prevail for that component. This file is generated
at image build time (scripts/third-party-notices.ts).

Alpine Linux and Node.js (in the image, not in this file)
  The image is based on node:24-alpine and adds postgresql-client. The installed
  packages, versions and licences are listed in /licenses/apk-packages.txt of the image.
  Several are GPL or LGPL (for example busybox, apk-tools, alpine-baselayout and
  readline, which psql uses). They are separate programs and are not linked with
  ctxflow code. The corresponding source of each package is in the Alpine aports
  repository (https://gitlab.alpinelinux.org/alpine/aports) at the release branch of
  the base image and at https://dl-cdn.alpinelinux.org/alpine/. The Node.js licence is
  in /usr/local/LICENSE of the image.`,
    ),
    section(
      "Fonts (SIL Open Font License 1.1)",
      `Space Grotesk and JetBrains Mono, self-hosted as woff2 files in /assets (bundled from the @fontsource packages).

${staticText("OFL-SpaceGrotesk.txt")}

------------------------------------------------------------------------------

${staticText("OFL-JetBrainsMono.txt")}`,
    ),
    section(
      "Copied sources",
      `shadcn-vue components in app/src/components/ui (MIT), derived from shadcn/ui (MIT).

${staticText("shadcn-vue-LICENSE.txt")}

------------------------------------------------------------------------------

${staticText("shadcn-ui-LICENSE.txt")}

------------------------------------------------------------------------------

server/ingest/otlp.proto is a modified, trimmed copy of opentelemetry-proto v1.5.0
(Copyright 2019, OpenTelemetry Authors) and of google.rpc.Status (Copyright 2026 Google LLC),
both under the Apache License 2.0:

${staticText("Apache-2.0.txt")}`,
    ),
    section(
      `npm packages (${pkgs.length}): bundled into the server, traced into it, or inlined into the client`,
      "Packages with the same licence text are grouped.",
    ),
  ];
  for (const { text, pkgs: group } of groups) {
    const list = group.map((p) => `${p.name}@${p.version} (${p.license})`);
    parts.push(`${list.join("\n")}\n\n${text}\n\n${"-".repeat(78)}\n`);
  }
  return parts.join("\n");
}

const out = resolve(ROOT, process.argv[2] ?? ".output/THIRD_PARTY_NOTICES.txt");
if (!existsSync(OUTPUT)) throw new Error("No .output: run `pnpm build` first.");
mkdirSync(dirname(out), { recursive: true });
const pkgs = collect();
writeFileSync(out, render(pkgs));
console.log(`${out}: ${pkgs.length} packages`);
