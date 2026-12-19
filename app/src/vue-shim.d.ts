// Single-file components for type-aware ESLint, whose TypeScript program cannot read .vue files.
// `vue-tsc` (pnpm typecheck) resolves the real files and ignores this fallback.
declare module "*.vue" {
  import type { DefineComponent } from "vue";
  const component: DefineComponent;
  export default component;
}
