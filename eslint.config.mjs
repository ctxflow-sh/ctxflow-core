// @ts-check
import enterpriseHeader from "./eslint-rules/enterprise-header.mjs";
import eslintComments from "@eslint-community/eslint-plugin-eslint-comments";
import js from "@eslint/js";
import { defineConfig } from "eslint/config";
import jsdoc from "eslint-plugin-jsdoc";
import { importX } from "eslint-plugin-import-x";
import sonarjs from "eslint-plugin-sonarjs";
import vue from "eslint-plugin-vue";
import globals from "globals";
import { fileURLToPath } from "node:url";
import tseslint from "typescript-eslint";

const rootDir = fileURLToPath(new URL(".", import.meta.url));

// Files that no tsconfig covers (root tooling configs, .mjs): no type information, so no typed rules.
const untypedFiles = [
  "**/*.mjs",
  "vite.config.ts",
  "openapi-ts.config.ts",
  // The ratchet scripts are frozen (see AGENTS.md) and hold findings that type information would add to the quality baseline.
  "scripts/check-api.ts",
  "scripts/quality.ts",
];

export default defineConfig(
  {
    ignores: [
      "dist/**",
      // Git worktrees of this repo and build output: not part of the project.
      ".claude/**",
      ".output/**",
      // The API client generated from the Go OpenAPI document (openapi-ts.config.ts).
      "app/src/generated/**",
      // The built web app that `make -C go spa` copies into the Go binary (git-ignored).
      "go/internal/spa/web/**",
    ],
  },
  js.configs.recommended,
  tseslint.configs.recommendedTypeChecked,
  // The Vue rules apply to .vue files only.
  ...vue.configs["flat/recommended"].map((config) => ({
    ...config,
    files: config.files ?? ["**/*.vue"],
  })),
  {
    // Type information: each file is typed by the tsconfig that checks it (see `pnpm typecheck`).
    files: ["**/*.{ts,mts,cts,vue}"],
    languageOptions: {
      parserOptions: {
        tsconfigRootDir: rootDir,
        extraFileExtensions: [".vue"],
      },
    },
  },
  {
    files: ["app/**/*.{ts,vue}"],
    languageOptions: { parserOptions: { project: ["app/tsconfig.json"] } },
  },
  {
    files: ["shared/**/*.ts"],
    languageOptions: { parserOptions: { project: ["shared/tsconfig.json"] } },
  },
  {
    files: ["scripts/**/*.ts"],
    languageOptions: { parserOptions: { project: ["tsconfig.scripts.json"] } },
  },
  {
    files: ["tests/**/*.ts", "playwright.config.ts"],
    languageOptions: { parserOptions: { project: ["tsconfig.tests.json"] } },
  },
  {
    files: ["**/*.vue"],
    languageOptions: { parserOptions: { parser: tseslint.parser } },
  },
  {
    // Vitest's asymmetric matchers (`expect.any(Number)`) are typed `any` on purpose, so that they fit any field.
    files: ["tests/**/*.ts"],
    rules: { "@typescript-eslint/no-unsafe-assignment": "off" },
  },
  {
    files: untypedFiles,
    extends: [tseslint.configs.disableTypeChecked],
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
    files: ["**/*.{ts,mts,cts,vue}"],
    // TypeScript reports undefined names itself.
    rules: { "no-undef": "off" },
  },
  {
    files: ["app/**/*.{ts,vue}"],
    languageOptions: { globals: globals.browser },
  },
  {
    files: ["**/*.mjs", "scripts/**/*.ts"],
    languageOptions: { globals: globals.node },
  },
  {
    // The web app and the shared types run in the browser: the database driver and the protobuf runtime belong to the tests only.
    files: ["app/**/*.{ts,vue}", "shared/**/*.ts"],
    rules: {
      "no-restricted-imports": [
        "error",
        {
          // The roots of the chart library pull every chart, maps and 3D included: import each part.
          paths: ["@unovis/ts", "@unovis/vue"],
          patterns: ["postgres", "protobufjs", "protobufjs/*"],
        },
      ],
    },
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
    // Baseline style and import rules for TypeScript and Vue files.
    // typescript-eslint's `eslint-recommended` override targets .ts only, so the core rules also cover .vue.
    files: ["**/*.{ts,mts,cts,vue}"],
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
    // The enterprise code (ee/LICENSE) carries its own license header, and nothing else does (see eslint-rules).
    files: ["**/*.{js,mjs,cjs,ts,mts,cts,vue}"],
    plugins: { ctxflow: enterpriseHeader },
    rules: { "ctxflow/enterprise-header": "error" },
  },
);
