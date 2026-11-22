// @ts-check
// Quality-only rules, measured by scripts/quality.ts (never part of `pnpm lint`).
import jsdoc from "eslint-plugin-jsdoc";
import sonarjs from "eslint-plugin-sonarjs";
import base from "./eslint.config.mjs";

export default base.append({
  files: [
    "app/**/*.{ts,vue}",
    "server/**/*.ts",
    "shared/**/*.ts",
    "scripts/**/*.ts",
  ],
  ignores: [
    "server/semconv/generated.ts",
    "server/db/migrations/meta/**",
    "app/components/ui/**",
  ],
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
});
