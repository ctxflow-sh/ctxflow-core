import type { RouteRecordRaw } from "vue-router";

/** Landing, organization, members, account and license pages. */
export const organizationRoutes: RouteRecordRaw[] = [
  {
    path: "/",
    component: () => import("@/pages/HomePage.vue"),
    meta: { layout: "default", fullBleed: true },
  },
  {
    path: "/organization",
    component: () => import("@/pages/OrganizationPage.vue"),
    meta: { layout: "default", fullBleed: true },
  },
  {
    path: "/members",
    component: () => import("@/pages/MembersPage.vue"),
    meta: { layout: "default", fullBleed: true },
  },
  {
    path: "/credentials",
    component: () => import("@/pages/CredentialsPage.vue"),
    meta: { layout: "default", fullBleed: true },
  },
  {
    path: "/account",
    component: () => import("@/pages/AccountPage.vue"),
    meta: { layout: "default", fullBleed: true },
  },
  {
    path: "/demo",
    component: () => import("@/pages/DemoPage.vue"),
    meta: { layout: "default", fullBleed: true },
  },
  {
    path: "/license",
    component: () => import("@/pages/license/LicensePage.vue"),
    meta: { layout: "default", fullBleed: true },
  },
  {
    path: "/license/activate",
    component: () => import("@/pages/license/LicenseActivatePage.vue"),
    meta: { layout: "default", fullBleed: true },
  },
];
