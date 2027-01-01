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
    // Rules, History and Channels; without a tab it is Rules.
    path: "/projects/:id/alerts/:tab(rules|history|channels)?",
    component: () => import("@/pages/ProjectAlertsPage.vue"),
    meta: { layout: "default" },
  },
  {
    path: "/projects/:id/end-users",
    component: () => import("@/pages/ProjectEndUsersPage.vue"),
    meta: { layout: "default" },
  },
  {
    // One page with a tab per address; without one it opens the annotation fields.
    path: "/projects/:id/settings/evals/:tab(judge-prompts|model-connections)?",
    component: () => import("@/pages/ProjectEvalsSettingsPage.vue"),
    meta: { layout: "default" },
  },
  {
    path: "/projects/:id/settings/model-prices",
    component: () => import("@/pages/ProjectModelPricesPage.vue"),
    meta: { layout: "default" },
  },
];
