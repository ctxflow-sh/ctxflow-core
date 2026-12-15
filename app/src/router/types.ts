import "vue-router";

declare module "vue-router" {
  interface RouteMeta {
    /** Layout around the page: the app shell, or the bare centered one of the sign-in pages. */
    layout: "default" | "auth";
    /** The page fills the main area edge to edge: the shell adds no padding around it. */
    bleed?: boolean;
  }
}

export {};
