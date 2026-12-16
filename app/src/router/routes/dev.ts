import type { RouteRecordRaw } from "vue-router";

/** Pages that exist in development only: the production build drops the route and the page. */
export const devRoutes: RouteRecordRaw[] = import.meta.env.DEV
  ? [
      {
        path: "/ui-kit",
        component: () => import("@/pages/UiKitPage.vue"),
        meta: { layout: "default", fullBleed: true },
      },
    ]
  : [];
