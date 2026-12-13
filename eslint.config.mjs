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

/** npm packages that exist only on the server: the SPA bundle (web/ and the shared/ code it compiles) must never pull them in. */
const SERVER_ONLY_PACKAGES = [
  "drizzle-orm",
  "drizzle-orm/*",
  "postgres",
  "nodemailer",
  "protobufjs",
  "protobufjs/*",
  "h3",
  // The oRPC server, its OpenAPI generator and the zod converters; the browser uses `@orpc/client`, `@orpc/contract`, `@orpc/openapi-client` and `@orpc/tanstack-query`.
  "@orpc/server",
  "@orpc/server/*",
  "@orpc/openapi",
  "@orpc/openapi/*",
  "@orpc/json-schema",
  "@orpc/zod",
  "@orpc/zod/*",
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
  // The Vue rules apply to .vue files only.
  ...vue.configs["flat/recommended"].map((config) => ({
    ...config,
    files: config.files ?? ["**/*.vue"],
  })),
  {
    files: ["**/*.vue"],
    languageOptions: { parserOptions: { parser: tseslint.parser } },
  },
  {
    files: ["**/*.vue"],
    plugins: { vue },
    rules: {
      // Optional TS-typed props are `undefined` by design (shadcn-vue idiom).
      "vue/require-default-prop": "off",
      // Formatting is owned by Prettier.
      "vue/html-self-closing": "off",
      "vue/singleline-html-element-content-newline": "off",
      "vue/multiline-html-element-content-newline": "off",
      "vue/html-indent": "off",
      "vue/max-attributes-per-line": "off",
      "vue/html-closing-bracket-newline": "off",
      "vue/html-closing-bracket-spacing": "off",
      "vue/html-quotes": "off",
      "vue/mustache-interpolation-spacing": "off",
      "vue/no-multi-spaces": "off",
      "vue/no-spaces-around-equal-signs-in-attribute": "off",
      // Pages and layouts are named by their route (index.vue, [id].vue).
      "vue/multi-word-component-names": "off",
      "vue/no-multiple-template-root": "error",
    },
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
      // A leading underscore marks a parameter that is required by a signature but unused.
      "@typescript-eslint/no-unused-vars": [
        "error",
        { argsIgnorePattern: "^_", varsIgnorePattern: "^_" },
      ],
    },
  },
  {
    // Rules the Nuxt ESLint config had on (kept so lint does not get looser), with the same severities.
    // typescript-eslint's `eslint-recommended` override targets .ts only, so the core rules also cover .vue.
    files: ["**/*.{ts,vue}"],
    plugins: { "import-x": importX },
    rules: {
      "no-var": "error",
      "prefer-const": "error",
      "prefer-rest-params": "error",
      "prefer-spread": "error",
      "@typescript-eslint/consistent-type-imports": [
        "error",
        { prefer: "type-imports", disallowTypeAnnotations: false },
      ],
      "@typescript-eslint/no-dynamic-delete": "error",
      "@typescript-eslint/no-extraneous-class": "error",
      "@typescript-eslint/no-import-type-side-effects": "error",
      "@typescript-eslint/no-invalid-void-type": "error",
      "@typescript-eslint/no-non-null-asserted-nullish-coalescing": "error",
      "@typescript-eslint/no-useless-constructor": "error",
      "@typescript-eslint/prefer-literal-enum-member": "error",
      "@typescript-eslint/unified-signatures": "error",
      "import-x/first": "error",
      "import-x/no-duplicates": "error",
      "import-x/no-mutable-exports": "error",
      "import-x/no-named-default": "error",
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
    // Procedures fail only with the errors their contract declares (`errors.CODE(...)`, typed and
    // documented in the spec). `server/orpc/infra/` builds the envelope and may use the raw ones.
    files: ["server/orpc/**/*.ts"],
    ignores: ["server/orpc/infra/**"],
    rules: {
      "no-restricted-syntax": [
        "error",
        {
          selector: "CallExpression[callee.name='createError']",
          message:
            "Throw a declared error (`errors.CODE(...)`), not an h3 createError.",
        },
        {
          selector: "NewExpression[callee.name='ORPCError']",
          message:
            "Throw a declared error (`errors.CODE(...)`), not a bare ORPCError.",
        },
      ],
    },
  },
  {
    files: ["web/**/*.{ts,vue}", "shared/**/*.ts"],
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
