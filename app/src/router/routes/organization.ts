import type { RouteRecordRaw } from "vue-router";

/** Landing, organization, single sign-on, members, account, notifications and license pages. */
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
    path: "/organization/sso",
    component: () => import("@/pages/ee/SsoPage.vue"),
    meta: { layout: "default" },
  },
  {
    path: "/members",
    component: () => import("@/pages/MembersPage.vue"),
    meta: { layout: "default" },
  },
  {
    path: "/credentials",
    component: () => import("@/pages/CredentialsPage.vue"),
    meta: { layout: "default" },
  },
  {
    path: "/account",
    component: () => import("@/pages/AccountPage.vue"),
    meta: { layout: "default" },
  },
  {
    path: "/notifications",
    component: () => import("@/pages/NotificationsPage.vue"),
    meta: { layout: "default" },
  },
  {
    path: "/demo",
    component: () => import("@/pages/DemoPage.vue"),
    meta: { layout: "default" },
  },
  {
    path: "/license",
    component: () => import("@/pages/license/LicensePage.vue"),
    meta: { layout: "default" },
  },
  {
    path: "/license/activate",
    component: () => import("@/pages/license/LicenseActivatePage.vue"),
    meta: { layout: "default" },
  },
];
