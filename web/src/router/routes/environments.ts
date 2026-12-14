import type { RouteRecordRaw } from "vue-router";
import PendingPortPage from "@/pages/PendingPortPage.vue";
import { suspended } from "@/router/suspended";

const BASE = "/projects/:id/environments/:environmentId";

/** The views of one environment (Health is the environment root). */
export const environmentRoutes: RouteRecordRaw[] = [
  { path: BASE, component: PendingPortPage, meta: { layout: "default" } },
  {
    path: `${BASE}/app-calls`,
    component: suspended(() => import("@/pages/AppCallsPage.vue")),
    meta: { layout: "default" },
  },
  {
    path: `${BASE}/data-received`,
    component: PendingPortPage,
    meta: { layout: "default" },
  },
  {
    path: `${BASE}/documents`,
    component: suspended(() => import("@/pages/DocumentsPage.vue")),
    meta: { layout: "default" },
  },
  {
    path: `${BASE}/index-health`,
    component: suspended(() => import("@/pages/IndexHealthPage.vue")),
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
    component: suspended(() => import("@/pages/SourcesPage.vue")),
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
    component: suspended(() => import("@/pages/RecordsPage.vue")),
    meta: { layout: "default" },
  },
  {
    path: `${BASE}/records/detail`,
    component: suspended(() => import("@/pages/RecordDetailPage.vue")),
    meta: { layout: "default" },
  },
  {
    path: `${BASE}/traces`,
    component: suspended(() => import("@/pages/TracesPage.vue")),
    meta: { layout: "default" },
  },
  {
    path: `${BASE}/traces/:traceRef`,
    component: suspended(() => import("@/pages/TracePage.vue")),
    meta: { layout: "default" },
  },
  {
    path: `${BASE}/turns/:turnRef`,
    component: suspended(() => import("@/pages/TurnPage.vue")),
    meta: { layout: "default" },
  },
];
