// @ts-check
import withNuxt from "./.nuxt/eslint.config.mjs";

export default withNuxt({
  rules: {
    "@typescript-eslint/no-explicit-any": "error",
    // Optional TS-typed props are `undefined` by design (shadcn-vue idiom).
    "vue/require-default-prop": "off",
    // Formatting is owned by Prettier.
    "vue/html-self-closing": "off",
  },
});
