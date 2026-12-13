// @ts-check
import eslintComments from "@eslint-community/eslint-plugin-eslint-comments";
import js from "@eslint/js";
import { defineConfig } from "eslint/config";
import jsdoc from "eslint-plugin-jsdoc";
import { createNodeResolver, importX } from "eslint-plugin-import-x";
import sonarjs from "eslint-plugin-sonarjs";
import vue from "eslint-plugin-vue";
import globals from "globals";
import tseslint from "typescript-eslint";

/** npm packages that exist only on the server: the SPA bundle must never pull them in. */
const SERVER_ONLY_PACKAGES = [
  "drizzle-orm",
  "drizzle-orm/*",
  "postgres",
  "nodemailer",
  "protobufjs",
  "protobufjs/*",
  "h3",
  "nitropack",
  "nitropack/*",
  // The Better Auth server entry and its adapters; `better-auth/vue` and `better-auth/client/*` are the browser client.
  "better-auth",
  "better-auth/adapters/*",
  "better-auth/node",
  "better-auth/api",
  "better-auth/crypto",
  "better-auth/db",
  "better-auth/db/*",
];

/** A `no-restricted-paths` zone: files in `target` may not import from `from`. */
const zone = (target, from, message) => ({ target, from, message });

export default defineConfig(
  {
    ignores: [
      // The old Nuxt app, kept as a reference until the SPA in web/ replaces it; then it is deleted.
      "app/**",
      ".nitro/**",
      ".output/**",
      ".nuxt/**",
      "dist/**",
      // Standalone Ajv output (scripts/compile-validators.ts).
      "server/semconv/*.generated.mjs",
      "server/ingest/otlp.generated.*",
    ],
  },
  js.configs.recommended,
  tseslint.configs.recommended,
  vue.configs["flat/recommended"],
  {
    files: ["**/*.vue"],
    languageOptions: { parserOptions: { parser: tseslint.parser } },
  },
  {
    files: ["**/*.{ts,vue}"],
    // TypeScript reports undefined names itself.
    rules: { "no-undef": "off" },
  },
  {
    files: ["web/**/*.{ts,vue}"],
    languageOptions: { globals: globals.browser },
  },
  {
    files: ["**/*.mjs", "scripts/**/*.ts", "server/**/*.ts"],
    languageOptions: { globals: globals.node },
  },
  {
    // Registered (rules off) so `eslint-disable-next-line sonarjs/... -- reason` is valid here;
    // eslint.quality.config.mjs turns the rules on. Suppressed findings are not counted by `pnpm quality`.
    // Off here because the sonarjs directives look unused while their rules are off; the quality config reports stale ones.
    linterOptions: { reportUnusedDisableDirectives: "off" },
    plugins: {
      jsdoc,
      sonarjs,
      "@eslint-community/eslint-comments": eslintComments,
    },
    rules: {
      // A disable comment must say why (`-- reason`).
      "@eslint-community/eslint-comments/require-description": "error",
      "@typescript-eslint/no-explicit-any": "error",
      // Optional TS-typed props are `undefined` by design (shadcn-vue idiom).
      "vue/require-default-prop": "off",
      // Formatting is owned by Prettier.
      "vue/html-self-closing": "off",
      "vue/singleline-html-element-content-newline": "off",
      "vue/multiline-html-element-content-newline": "off",
      // A leading underscore marks a parameter that is required by a signature but unused.
      "@typescript-eslint/no-unused-vars": [
        "error",
        { argsIgnorePattern: "^_", varsIgnorePattern: "^_" },
      ],
    },
  },
  {
    // The app <-> server boundary: web/ (the SPA), server/ (Nitro) and shared/ (used by both).
    // The tsconfig projects enforce it for types too (web/tsconfig.json cannot see server/).
    files: ["web/**/*.{ts,vue}", "server/**/*.ts", "shared/**/*.ts"],
    plugins: { "import-x": importX },
    settings: {
      "import-x/resolver-next": [
        createNodeResolver({
          extensions: [".ts", ".vue", ".js", ".mjs", ".json"],
        }),
      ],
    },
    rules: {
      "import-x/no-restricted-paths": [
        "error",
        {
          basePath: import.meta.dirname,
          zones: [
            zone(
              "./web",
              "./server",
              "web/ must not import server/: share code through shared/.",
            ),
            zone(
              "./server",
              "./web",
              "server/ must not import web/: share code through shared/.",
            ),
            zone("./shared", "./server", "shared/ must not import server/."),
            zone("./shared", "./web", "shared/ must not import web/."),
            zone("./shared", "./app", "shared/ must not import the old app/."),
          ],
        },
      ],
    },
  },
  {
    files: ["web/**/*.{ts,vue}"],
    rules: {
      "no-restricted-imports": [
        "error",
        {
          paths: SERVER_ONLY_PACKAGES.filter(
            (name) => !name.endsWith("/*"),
          ).map((name) => ({
            name,
            message: "Server-only package: it must not reach the SPA bundle.",
          })),
          patterns: [
            {
              group: SERVER_ONLY_PACKAGES.filter((name) => name.endsWith("/*")),
              message: "Server-only package: it must not reach the SPA bundle.",
            },
          ],
        },
      ],
    },
  },
);
