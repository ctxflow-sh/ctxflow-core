import { fileURLToPath } from "node:url";
import { defineNitroConfig } from "nitropack/config";
import pkg from "./package.json" with { type: "json" };
import journal from "./server/db/migrations/meta/_journal.json" with { type: "json" };

/** The newest migration of this build: the server refuses a database that has not applied it. */
const lastMigration = journal.entries.at(-1);
if (!lastMigration) throw new Error("migrations journal has no entries");

/** True only in the build the integration and e2e tests run against (tests/support/stack.ts). */
const testBuild = process.env.CTXFLOW_TEST_BUILD === "1";
const at = (path: string): string =>
  fileURLToPath(new URL(path, import.meta.url));

// https://nitro.build/config
export default defineNitroConfig({
  compatibilityDate: "2026-11-21",
  srcDir: "server",
  // `#shared` -> shared/, for server code, Vite (vite.config.ts) and the tsconfig projects.
  alias: { "#shared": at("./shared") },
  // The SPA that Vite builds into dist/app: hashed assets are public and immutable (a new build
  // changes their names); the files of public/ (favicons, manifest, brand images) are served at the
  // root. index.html is a server asset that the renderer returns for deep links.
  publicAssets: [
    { dir: at("./dist/app/assets"), baseURL: "/assets", maxAge: 31536000 },
    { dir: at("./public"), baseURL: "/", maxAge: 3600 },
  ],
  // `spa` is the SPA shell; `demo-sample` is the gzipped OTLP fixture of the demo agent
  // (server/demo-agent/sample.ts), bundled so Workers need no file system.
  serverAssets: [
    { baseName: "spa", dir: at("./dist/app"), pattern: "index.html" },
    {
      baseName: "demo-sample",
      dir: at("./server/demo-agent/sample"),
      pattern: "*.json.gz",
    },
  ],
  renderer: at("./server/spa-renderer.ts"),
  // One error shape for /api (server/error-handler.ts); everything else keeps Nitro's handler.
  errorHandler: at("./server/error-handler.ts"),
  // No auto-imports: every h3, Nitro runtime and server/utils dependency is an explicit import.
  imports: false,
  esbuild: { options: { target: "es2022" } },
  experimental: { tasks: true },
  // The text retention sweep, the purge of deleted environments, projects and
  // organizations, the ledger retention sweep and the sweep of expired OAuth and auth rows.
  scheduledTasks: {
    "* * * * *": ["text:sweep", "purge:sweep", "ledger:sweep", "auth:sweep"],
  },
  // Used by the `cloudflare_module` preset only (`pnpm build:workers`): the Worker config is
  // `wrangler.jsonc`; Nitro merges it into `.output/server/wrangler.json`.
  cloudflare: { deployConfig: true, nodeCompat: true },
  // Build-time switch for what exists only in the test build: a paid feature and three routes
  // (server/entitlements/test-feature.ts, server/ee, server/test-build). In any other build the constant is `false`,
  // that code is dropped, and `pnpm check:bundle` fails if its names are still in the output.
  // `__CTXFLOW_VERSION__` is the version of package.json, inlined so the bundle does not carry the whole file.
  // `__CTXFLOW_SCHEMA_WHEN__` and `__CTXFLOW_SCHEMA_TAG__` are the `when` and `tag` of the last journal entry
  // (the journal is not in the bundle): the schema version the server checks at start.
  replace: {
    __CTXFLOW_TEST_BUILD__: JSON.stringify(testBuild),
    __CTXFLOW_VERSION__: JSON.stringify(pkg.version),
    __CTXFLOW_SCHEMA_WHEN__: JSON.stringify(lastMigration.when),
    __CTXFLOW_SCHEMA_TAG__: JSON.stringify(lastMigration.tag),
  },
  handlers: testBuild
    ? [
        {
          route: "/api/_test/paid-feature",
          method: "get",
          handler: at("./server/ee/test-route.ts"),
        },
        {
          route: "/api/_test/limit",
          method: "get",
          handler: at("./server/ee/test-limit-route.ts"),
        },
        {
          route: "/api/_test/cimd-document",
          method: "post",
          handler: at("./server/test-build/cimd-documents.ts"),
        },
        {
          route: "/api/_test/revoke-consent",
          method: "post",
          handler: at("./server/test-build/revoke-consent-route.ts"),
        },
        {
          route: "/api/_test/tasks/:name",
          method: "post",
          handler: at("./server/test-build/run-task-route.ts"),
        },
        {
          route: "/api/_test/purge/idle",
          method: "post",
          handler: at("./server/test-build/purge-idle-route.ts"),
        },
      ]
    : [],
  // Worker entry with a request body cap (see workers/entry.ts); Workers build only.
  ...(process.env.NITRO_PRESET === "cloudflare_module"
    ? { entry: at("./workers/entry.ts") }
    : {}),
});
