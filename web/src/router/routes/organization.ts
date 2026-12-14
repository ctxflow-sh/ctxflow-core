import type { RouteRecordRaw } from "vue-router";
import PendingPortPage from "@/pages/PendingPortPage.vue";

/** Landing, organization, members, account and license pages. */
export const organizationRoutes: RouteRecordRaw[] = [
  { path: "/", component: PendingPortPage, meta: { layout: "default" } },
  {
    path: "/organization",
    component: PendingPortPage,
    meta: { layout: "default" },
  },
  { path: "/members", component: PendingPortPage, meta: { layout: "default" } },
  { path: "/account", component: PendingPortPage, meta: { layout: "default" } },
  { path: "/license", component: PendingPortPage, meta: { layout: "default" } },
  {
    path: "/license/activate",
    component: PendingPortPage,
    meta: { layout: "default" },
  },
];
