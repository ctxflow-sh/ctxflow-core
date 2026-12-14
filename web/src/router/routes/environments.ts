import type { RouteRecordRaw } from "vue-router";
import PendingPortPage from "@/pages/PendingPortPage.vue";

const BASE = "/projects/:id/environments/:environmentId";

/** The views of one environment (Health is the environment root). */
export const environmentRoutes: RouteRecordRaw[] = [
  {
    path: BASE,
    component: () =>
      import("@/pages/projects/[id]/environments/[environmentId]/index.vue"),
    meta: { layout: "default" },
  },
  {
    path: `${BASE}/app-calls`,
    component: PendingPortPage,
    meta: { layout: "default" },
  },
  {
    path: `${BASE}/data-received`,
    component: () =>
      import("@/pages/projects/[id]/environments/[environmentId]/data-received.vue"),
    meta: { layout: "default" },
  },
  {
    path: `${BASE}/documents`,
    component: PendingPortPage,
    meta: { layout: "default" },
  },
  {
    path: `${BASE}/index-health`,
    component: PendingPortPage,
    meta: { layout: "default" },
  },
  {
    path: `${BASE}/keys`,
    component: () =>
      import("@/pages/projects/[id]/environments/[environmentId]/keys.vue"),
    meta: { layout: "default" },
  },
  {
    path: `${BASE}/settings`,
    component: () =>
      import("@/pages/projects/[id]/environments/[environmentId]/settings.vue"),
    meta: { layout: "default" },
  },
  {
    path: `${BASE}/sources`,
    component: PendingPortPage,
    meta: { layout: "default" },
  },
  {
    path: `${BASE}/tools`,
    component: () =>
      import("@/pages/projects/[id]/environments/[environmentId]/tools.vue"),
    meta: { layout: "default" },
  },
  {
    path: `${BASE}/usage`,
    component: () =>
      import("@/pages/projects/[id]/environments/[environmentId]/usage.vue"),
    meta: { layout: "default" },
  },
  {
    path: `${BASE}/conversations`,
    component: () =>
      import("@/pages/projects/[id]/environments/[environmentId]/conversations/index.vue"),
    meta: { layout: "default" },
  },
  {
    path: `${BASE}/conversations/:conversationRef`,
    component: () =>
      import("@/pages/projects/[id]/environments/[environmentId]/conversations/[conversationRef].vue"),
    meta: { layout: "default" },
  },
  {
    path: `${BASE}/pipelines`,
    component: () =>
      import("@/pages/projects/[id]/environments/[environmentId]/pipelines/index.vue"),
    meta: { layout: "default" },
  },
  {
    path: `${BASE}/pipelines/:runRef`,
    component: () =>
      import("@/pages/projects/[id]/environments/[environmentId]/pipelines/[runRef].vue"),
    meta: { layout: "default" },
  },
  {
    path: `${BASE}/records`,
    component: PendingPortPage,
    meta: { layout: "default" },
  },
  {
    path: `${BASE}/records/detail`,
    component: PendingPortPage,
    meta: { layout: "default" },
  },
  {
    path: `${BASE}/traces`,
    component: PendingPortPage,
    meta: { layout: "default" },
  },
  {
    path: `${BASE}/traces/:traceRef`,
    component: PendingPortPage,
    meta: { layout: "default" },
  },
  {
    path: `${BASE}/turns/:turnRef`,
    component: PendingPortPage,
    meta: { layout: "default" },
  },
];
