import type { RouteRecordRaw } from "vue-router";

/** Sign-in and the pages of a user who has no active organization yet. All use the bare layout. */
export const authRoutes: RouteRecordRaw[] = [
  {
    path: "/login",
    component: () => import("@/pages/LoginPage.vue"),
    meta: { layout: "auth" },
  },
  {
    path: "/register",
    component: () => import("@/pages/RegisterPage.vue"),
    meta: { layout: "auth" },
  },
  {
    path: "/forgot-password",
    component: () => import("@/pages/ForgotPasswordPage.vue"),
    meta: { layout: "auth" },
  },
  {
    path: "/reset-password",
    component: () => import("@/pages/ResetPasswordPage.vue"),
    meta: { layout: "auth" },
  },
  {
    path: "/setup",
    component: () => import("@/pages/SetupPage.vue"),
    meta: { layout: "auth" },
  },
  {
    path: "/onboarding",
    component: () => import("@/pages/OnboardingPage.vue"),
    meta: { layout: "auth" },
  },
  {
    path: "/accept-invitation/:id",
    component: () => import("@/pages/AcceptInvitationPage.vue"),
    meta: { layout: "auth" },
  },
  {
    path: "/oauth/consent",
    component: () => import("@/pages/OAuthConsentPage.vue"),
    meta: { layout: "auth" },
  },
  {
    path: "/pending-organization/:id",
    component: () => import("@/pages/PendingOrganizationPage.vue"),
    meta: { layout: "auth" },
  },
];
