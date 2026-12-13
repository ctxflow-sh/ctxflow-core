// @ts-check
// Quality-only rules, measured by scripts/quality.ts (never part of `pnpm lint`).
import jsdoc from "eslint-plugin-jsdoc";
import sonarjs from "eslint-plugin-sonarjs";
import base from "./eslint.config.mjs";

export default [
  ...base,
  {
    files: [
      "web/**/*.{ts,vue}",
      "server/**/*.ts",
      "shared/**/*.ts",
      "scripts/**/*.ts",
    ],
    ignores: [
      "server/semconv/generated.ts",
      "server/ingest/otlp.generated.d.ts",
      "server/db/migrations/meta/**",
      "web/src/components/ui/**",
    ],
    // Rules are on here, so a stale or unneeded eslint-disable is an error (counted as eslint/unused-directive).
    linterOptions: { reportUnusedDisableDirectives: "error" },
    plugins: { jsdoc, sonarjs },
    rules: {
      ...sonarjs.configs.recommended.rules,
      "sonarjs/cognitive-complexity": ["warn", 15],
      "jsdoc/require-jsdoc": [
        "warn",
        {
          publicOnly: true,
          require: {
            FunctionDeclaration: true,
            ClassDeclaration: true,
            ArrowFunctionExpression: false,
          },
          contexts: [
            "ExportNamedDeclaration > VariableDeclaration > VariableDeclarator > ArrowFunctionExpression",
          ],
        },
      ],
    },
  },
];
