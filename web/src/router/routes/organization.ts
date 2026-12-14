import type { RouteRecordRaw } from "vue-router";
import PendingPortPage from "@/pages/PendingPortPage.vue";

/** Landing, organization, members, account and license pages. */
export const organizationRoutes: RouteRecordRaw[] = [
  {
    path: "/",
    component: () => import("@/pages/HomePage.vue"),
    meta: { layout: "default" },
  },
  {
    path: "/organization",
    component: () => import("@/pages/OrganizationPage.vue"),
    meta: { layout: "default" },
  },
  {
    path: "/members",
    component: () => import("@/pages/MembersPage.vue"),
    meta: { layout: "default" },
  },
  {
    path: "/account",
    component: () => import("@/pages/AccountPage.vue"),
    meta: { layout: "default" },
  },
  {
    path: "/license",
    component: PendingPortPage,
    meta: { layout: "default" },
  },
  {
    path: "/license/activate",
    component: PendingPortPage,
    meta: { layout: "default" },
  },
];
