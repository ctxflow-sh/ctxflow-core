// Generates the third-party notices of the self-hosted image from the finished `nuxt build`.
// Why: Nitro traces ~60 npm packages into .output/server/node_modules without their LICENSE files, and the bundler
// strips licence comments from inlined code, so the image would carry third-party code with no notice.
// Package set (union): (1) packages with code in .output/server/node_modules, (2) packages inlined into the server
// chunks (read from the server source maps), (3) the runtime `dependencies` of package.json and their own
// `dependencies`, which covers the client bundle (it has no source maps); nuxt is not expanded (build tooling).
// Licence texts come from the installed packages (node_modules/.pnpm). A package without a licence file is listed with its declared licence (and the Apache-2.0 text when that is it) and a warning.
// Static texts (fonts, shadcn, Apache-2.0 for the copied proto) are read from licenses/.
// Usage: node scripts/third-party-notices.ts [out-file]   (default .output/public/third-party-notices.txt)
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
const NOT_EXPANDED = new Set(["nuxt"]);
// Build tools that never reach the output (their licences, e.g. MPL-2.0 lightningcss, are not obligations of the image).
const BUILD_ONLY = new Set(["@tailwindcss/vite"]);
const LICENSE_FILE = /^(licen[sc]e|copying|notice)(\..*)?$/i;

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

/** Direct runtime dependencies and their own dependencies (client bundle); nuxt is not expanded. */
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
  for (const name of [...names].sort()) {
    const dirs = store.get(name);
    if (!dirs) throw new Error(`${name}: not found in node_modules/.pnpm`);
    for (const dir of new Set(dirs.map((d) => realpathSync(d)))) {
      const manifest = readJson(join(dir, "package.json"));
      const version =
        typeof manifest.version === "string" ? manifest.version : "?";
      if (pkgs.some((p) => p.name === name && p.version === version)) continue;
      pkgs.push({ name, version, license: licenseOf(manifest), dir });
    }
  }
  return pkgs;
}

/** Licence files of the package; empty when it publishes none (reported by the caller). */
function licenseText(pkg: Pkg): string {
  const files = readdirSync(pkg.dir)
    .filter((f) => LICENSE_FILE.test(f))
    .sort();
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

function render(pkgs: Pkg[]): string {
  const byText = new Map<string, { text: string; pkgs: Pkg[] }>();
  const missing: Pkg[] = [];
  for (const pkg of pkgs) {
    let text = licenseText(pkg);
    if (text === "") {
      missing.push(pkg);
      text = `No licence file is published in this package. Declared licence: ${pkg.license}.${
        pkg.license === "Apache-2.0"
          ? `\n\n${staticText("Apache-2.0.txt")}`
          : ""
      }`;
    }
    const key = createHash("sha256").update(text).digest("hex");
    const group = byText.get(key) ?? { text, pkgs: [] };
    group.pkgs.push(pkg);
    byText.set(key, group);
  }
  for (const pkg of missing)
    console.warn(
      `warning: ${pkg.name}@${pkg.version} (${pkg.license}) has no licence file`,
    );
  const groups = [...byText.values()].sort((a, b) =>
    (a.pkgs[0]?.name ?? "").localeCompare(b.pkgs[0]?.name ?? ""),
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
      `Space Grotesk and JetBrains Mono, self-hosted as woff2 files in /_nuxt/fonts.

${staticText("OFL-SpaceGrotesk.txt")}

------------------------------------------------------------------------------

${staticText("OFL-JetBrainsMono.txt")}`,
    ),
    section(
      "Copied sources",
      `shadcn-vue components in app/components/ui (MIT), derived from shadcn/ui (MIT).

${staticText("shadcn-vue-LICENSE.txt")}

------------------------------------------------------------------------------

${staticText("shadcn-ui-LICENSE.txt")}

------------------------------------------------------------------------------

server/ingest/otlp.proto is a modified, trimmed copy of opentelemetry-proto v1.5.0
(Copyright 2019, OpenTelemetry Authors) and of google.rpc.Status (Copyright Google LLC),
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

const out = resolve(
  ROOT,
  process.argv[2] ?? ".output/public/third-party-notices.txt",
);
if (!existsSync(OUTPUT)) throw new Error("No .output: run `pnpm build` first.");
mkdirSync(dirname(out), { recursive: true });
const pkgs = collect();
writeFileSync(out, render(pkgs));
console.log(`${out}: ${pkgs.length} packages`);
