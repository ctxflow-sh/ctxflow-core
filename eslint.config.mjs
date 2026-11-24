// @ts-check
import eslintComments from "@eslint-community/eslint-plugin-eslint-comments";
import jsdoc from "eslint-plugin-jsdoc";
import sonarjs from "eslint-plugin-sonarjs";
import withNuxt from "./.nuxt/eslint.config.mjs";

export default withNuxt(
  // Standalone Ajv output (scripts/compile-validators.ts).
  {
    ignores: [
      "server/semconv/*.generated.mjs",
      "server/ingest/otlp.generated.*",
    ],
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
    },
  },
);
