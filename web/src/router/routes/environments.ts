import type { RouteRecordRaw } from "vue-router";
import PendingPortPage from "@/pages/PendingPortPage.vue";

const BASE = "/projects/:id/environments/:environmentId";

/** The views of one environment (Health is the environment root). */
export const environmentRoutes: RouteRecordRaw[] = [
  { path: BASE, component: PendingPortPage, meta: { layout: "default" } },
  {
    path: `${BASE}/app-calls`,
    component: PendingPortPage,
    meta: { layout: "default" },
  },
  {
    path: `${BASE}/data-received`,
    component: PendingPortPage,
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
    component: PendingPortPage,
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
