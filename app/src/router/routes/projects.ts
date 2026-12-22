import type { RouteRecordRaw } from "vue-router";

/** The project list and the pages of one project. */
export const projectRoutes: RouteRecordRaw[] = [
  {
    path: "/projects",
    component: () => import("@/pages/ProjectsPage.vue"),
    meta: { layout: "default" },
  },
  {
    path: "/projects/:id",
    component: () => import("@/pages/ProjectPage.vue"),
    meta: { layout: "default" },
  },
  {
    path: "/projects/:id/end-users",
    component: () => import("@/pages/ProjectEndUsersPage.vue"),
    meta: { layout: "default" },
  },
  {
    path: "/projects/:id/settings/evals",
    component: () => import("@/pages/ProjectEvalsSettingsPage.vue"),
    meta: { layout: "default" },
  },
];
