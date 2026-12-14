import type { RouteRecordRaw } from "vue-router";
import PendingPortPage from "@/pages/PendingPortPage.vue";

const BASE = "/projects/:id/environments/:environmentId";

/** The views of one environment (Health is the environment root). */
export const environmentRoutes: RouteRecordRaw[] = [
  { path: BASE, component: PendingPortPage, meta: { layout: "default" } },
  {
    path: `${BASE}/app-calls`,
    component: () =>
      import("@/pages/projects/[id]/environments/[environmentId]/app-calls.vue"),
    meta: { layout: "default" },
  },
  {
    path: `${BASE}/data-received`,
    component: PendingPortPage,
    meta: { layout: "default" },
  },
  {
    path: `${BASE}/documents`,
    component: () =>
      import("@/pages/projects/[id]/environments/[environmentId]/documents.vue"),
    meta: { layout: "default" },
  },
  {
    path: `${BASE}/index-health`,
    component: () =>
      import("@/pages/projects/[id]/environments/[environmentId]/index-health.vue"),
    meta: { layout: "default" },
  },
  {
    path: `${BASE}/keys`,
    component: PendingPortPage,
    meta: { layout: "default" },
  },
  {
    path: `${BASE}/settings`,
    component: PendingPortPage,
    meta: { layout: "default" },
  },
  {
    path: `${BASE}/sources`,
    component: () =>
      import("@/pages/projects/[id]/environments/[environmentId]/sources.vue"),
    meta: { layout: "default" },
  },
  {
    path: `${BASE}/tools`,
    component: PendingPortPage,
    meta: { layout: "default" },
  },
  {
    path: `${BASE}/usage`,
    component: PendingPortPage,
    meta: { layout: "default" },
  },
  {
    path: `${BASE}/conversations`,
    component: PendingPortPage,
    meta: { layout: "default" },
  },
  {
    path: `${BASE}/conversations/:conversationRef`,
    component: PendingPortPage,
    meta: { layout: "default" },
  },
  {
    path: `${BASE}/pipelines`,
    component: PendingPortPage,
    meta: { layout: "default" },
  },
  {
    path: `${BASE}/pipelines/:runRef`,
    component: PendingPortPage,
    meta: { layout: "default" },
  },
  {
    path: `${BASE}/records`,
    component: () =>
      import("@/pages/projects/[id]/environments/[environmentId]/records/index.vue"),
    meta: { layout: "default" },
  },
  {
    path: `${BASE}/records/detail`,
    component: () =>
      import("@/pages/projects/[id]/environments/[environmentId]/records/detail.vue"),
    meta: { layout: "default" },
  },
  {
    path: `${BASE}/traces`,
    component: () =>
      import("@/pages/projects/[id]/environments/[environmentId]/traces/index.vue"),
    meta: { layout: "default" },
  },
  {
    path: `${BASE}/traces/:traceRef`,
    component: () =>
      import("@/pages/projects/[id]/environments/[environmentId]/traces/[traceRef].vue"),
    meta: { layout: "default" },
  },
  {
    path: `${BASE}/turns/:turnRef`,
    component: () =>
      import("@/pages/projects/[id]/environments/[environmentId]/turns/[turnRef].vue"),
    meta: { layout: "default" },
  },
];
