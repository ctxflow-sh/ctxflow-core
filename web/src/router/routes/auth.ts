import type { RouteRecordRaw } from "vue-router";
import PendingPortPage from "@/pages/PendingPortPage.vue";

/** Sign-in and the pages of a user who has no active organization yet. All use the bare layout. */
export const authRoutes: RouteRecordRaw[] = [
  {
    path: "/login",
    component: () => import("@/pages/LoginPage.vue"),
    meta: { layout: "auth" },
  },
  {
    path: "/onboarding",
    component: PendingPortPage,
    meta: { layout: "auth" },
  },
  {
    path: "/accept-invitation/:id",
    component: PendingPortPage,
    meta: { layout: "auth" },
  },
  {
    path: "/pending-organization/:id",
    component: PendingPortPage,
    meta: { layout: "auth" },
  },
];
