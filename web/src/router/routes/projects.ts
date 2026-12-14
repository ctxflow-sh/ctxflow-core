import type { RouteRecordRaw } from "vue-router";
import PendingPortPage from "@/pages/PendingPortPage.vue";

/** The project list and the pages of one project. */
export const projectRoutes: RouteRecordRaw[] = [
  {
    path: "/projects",
    component: PendingPortPage,
    meta: { layout: "default" },
  },
  {
    path: "/projects/:id",
    component: PendingPortPage,
    meta: { layout: "default" },
  },
  {
    path: "/projects/:id/end-users",
    component: PendingPortPage,
    meta: { layout: "default" },
  },
];
