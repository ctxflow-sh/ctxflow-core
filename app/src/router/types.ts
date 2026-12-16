import "vue-router";

declare module "vue-router" {
  interface RouteMeta {
    /** Layout around the page: the app shell, or the bare centered one of the sign-in pages. */
    layout: "default" | "auth";
    /**
     * The page sits in the height-locked main area from `lg` up (below `lg` the window scrolls).
     * Set on every route of the default layout. The shell region scrolls and pads its content; a
     * page that manages its own height, scroll and padding marks a root element `data-page-edge`.
     */
    fullBleed?: boolean;
  }
}

export {};
