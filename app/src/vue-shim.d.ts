// Single-file components for type-aware ESLint, whose TypeScript program cannot read .vue files.
// `vue-tsc` resolves the real files first, but this fallback also hides a missing .vue import from `pnpm typecheck`:
// only `pnpm build` catches that.
declare module "*.vue" {
  import type { DefineComponent } from "vue";
  const component: DefineComponent;
  export default component;
}
