import { fileURLToPath } from "node:url";
import tailwindcss from "@tailwindcss/vite";

/** True only in the build the integration and e2e tests run against (tests/support/stack.ts). */
const testBuild = process.env.CTXFLOW_TEST_BUILD === "1";

// https://nuxt.com/docs/api/configuration/nuxt-config
export default defineNuxtConfig({
  compatibilityDate: "2026-11-21",
  devtools: { enabled: true },
  modules: [
    "@nuxt/eslint",
    "@nuxt/fonts",
    "@nuxtjs/color-mode",
    "shadcn-nuxt",
    // The internal page /ui-kit (component showcase) exists in `nuxt dev` only: production
    // builds drop their routes, so the paths give the normal 404 and the code is not bundled.
    (_options, nuxt) => {
      if (nuxt.options.dev) return;
      nuxt.hook("pages:extend", (pages) => {
        for (let i = pages.length - 1; i >= 0; i--) {
          if (/^\/ui-kit(\/|$)/.test(pages[i]?.path ?? "")) {
            pages.splice(i, 1);
          }
        }
      });
    },
  ],
  css: ["~/assets/css/main.css"],
  vite: { plugins: [tailwindcss()] },
  typescript: { strict: true, typeCheck: false },
  // Dark is the brand-primary theme; the class goes on <html>.
  colorMode: {
    preference: "dark",
    fallback: "dark",
    classSuffix: "",
    storageKey: "ctxflow-color-mode",
  },
  fonts: {
    families: [
      {
        name: "Space Grotesk",
        provider: "google",
        weights: [400, 500, 600, 700],
      },
      { name: "JetBrains Mono", provider: "google", weights: [400, 500, 600] },
    ],
  },
  shadcn: { prefix: "", componentDir: "./app/components/ui" },
  app: {
    head: {
      title: "ctxflow",
      htmlAttrs: { lang: "en" },
      link: [
        { rel: "icon", href: "/favicon.svg", type: "image/svg+xml" },
        { rel: "icon", href: "/favicon-32.png", sizes: "32x32" },
        { rel: "icon", href: "/favicon-16.png", sizes: "16x16" },
        { rel: "apple-touch-icon", href: "/apple-touch-icon.png" },
        { rel: "manifest", href: "/site.webmanifest" },
      ],
      meta: [{ name: "theme-color", content: "#0B0D11" }],
    },
  },
  nitro: {
    experimental: { tasks: true },
    // Sweep for chains the post-append hook missed (restart, failure), the text retention sweep
    // (ADR-014), the purge of deleted environments, projects and organizations and the ledger
    // retention sweep (ADR-021).
    scheduledTasks: {
      "* * * * *": [
        "normalize:sweep",
        "text:sweep",
        "purge:sweep",
        "ledger:sweep",
      ],
    },
    // Used by the `cloudflare_module` preset only (`pnpm build:workers`): the Worker config is
    // `wrangler.jsonc`; Nitro merges it into `.output/server/wrangler.json`.
    cloudflare: { deployConfig: true, nodeCompat: true },
    // Build-time switch for what exists only in the test build: a paid feature and two routes
    // (server/entitlements/test-feature.ts, server/ee). In any other build the constant is `false`,
    // that code is dropped, and `pnpm check:bundle` fails if its names are still in the output.
    replace: { __CTXFLOW_TEST_BUILD__: JSON.stringify(testBuild) },
    handlers: testBuild
      ? [
          {
            route: "/api/_test/paid-feature",
            method: "get",
            handler: fileURLToPath(
              new URL("./server/ee/test-route.ts", import.meta.url),
            ),
          },
          {
            route: "/api/_test/limit",
            method: "get",
            handler: fileURLToPath(
              new URL("./server/ee/test-limit-route.ts", import.meta.url),
            ),
          },
        ]
      : [],
    // Worker entry with a request body cap (see workers/entry.ts); Workers build only.
    ...(process.env.NITRO_PRESET === "cloudflare_module"
      ? { entry: fileURLToPath(new URL("./workers/entry.ts", import.meta.url)) }
      : {}),
  },
  runtimeConfig: {
    // Overridden at runtime by NUXT_DATABASE_URL.
    databaseUrl: "postgres://ctxflow_app:ctxflow_app@localhost:5432/ctxflow",
    // Ledger retention in days of a new environment (NUXT_LEDGER_RETENTION_DAYS); empty keeps forever.
    ledgerRetentionDays: "",
    // Named limits (shared/limits.ts). The code holds no figures: empty = no limit. Set at runtime by
    // NUXT_LIMITS_SPANS_PER_MONTH, NUXT_LIMITS_SPANS_HARD_CAP_FACTOR and NUXT_LIMITS_EXPORT_PER_DAY.
    limits: { spansPerMonth: "", spansHardCapFactor: "", exportPerDay: "" },
  },
});
