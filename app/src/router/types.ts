import "vue-router";

declare module "vue-router" {
  interface RouteMeta {
    /** Layout around the page: the app shell, or the bare centered one of the sign-in pages. */
    layout: "default" | "auth";
    /** A page that fills the height under the top bar and manages its own scroll and padding (from `lg` up). */
    fullBleed?: boolean;
  }
}

export {};
