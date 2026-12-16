import type { RouteRecordRaw } from "vue-router";

const BASE = "/projects/:id/environments/:environmentId";

/** The views of one environment (Health is the environment root). */
export const environmentRoutes: RouteRecordRaw[] = [
  {
    path: BASE,
    component: () =>
      import("@/pages/projects/[id]/environments/[environmentId]/index.vue"),
    meta: { layout: "default", fullBleed: true },
  },
  {
    path: `${BASE}/app-calls`,
    component: () =>
      import("@/pages/projects/[id]/environments/[environmentId]/app-calls.vue"),
    meta: { layout: "default", fullBleed: true },
  },
  {
    path: `${BASE}/data-received`,
    component: () =>
      import("@/pages/projects/[id]/environments/[environmentId]/data-received.vue"),
    meta: { layout: "default", fullBleed: true },
  },
  {
    path: `${BASE}/documents`,
    component: () =>
      import("@/pages/projects/[id]/environments/[environmentId]/documents.vue"),
    meta: { layout: "default", fullBleed: true },
  },
  {
    path: `${BASE}/index-health`,
    component: () =>
      import("@/pages/projects/[id]/environments/[environmentId]/index-health.vue"),
    meta: { layout: "default", fullBleed: true },
  },
  {
    path: `${BASE}/keys`,
    component: () =>
      import("@/pages/projects/[id]/environments/[environmentId]/keys.vue"),
    meta: { layout: "default", fullBleed: true },
  },
  {
    path: `${BASE}/settings`,
    component: () =>
      import("@/pages/projects/[id]/environments/[environmentId]/settings.vue"),
    meta: { layout: "default", fullBleed: true },
  },
  {
    path: `${BASE}/sources`,
    component: () =>
      import("@/pages/projects/[id]/environments/[environmentId]/sources.vue"),
    meta: { layout: "default", fullBleed: true },
  },
  {
    path: `${BASE}/tools`,
    component: () =>
      import("@/pages/projects/[id]/environments/[environmentId]/tools.vue"),
    meta: { layout: "default", fullBleed: true },
  },
  {
    path: `${BASE}/usage`,
    component: () =>
      import("@/pages/projects/[id]/environments/[environmentId]/usage.vue"),
    meta: { layout: "default", fullBleed: true },
  },
  {
    path: `${BASE}/conversations`,
    component: () =>
      import("@/pages/projects/[id]/environments/[environmentId]/conversations/index.vue"),
    meta: { layout: "default", fullBleed: true },
  },
  {
    path: `${BASE}/conversations/:conversationRef`,
    component: () =>
      import("@/pages/projects/[id]/environments/[environmentId]/conversations/[conversationRef].vue"),
    meta: { layout: "default", fullBleed: true },
  },
  {
    path: `${BASE}/pipelines`,
    component: () =>
      import("@/pages/projects/[id]/environments/[environmentId]/pipelines/index.vue"),
    meta: { layout: "default", fullBleed: true },
  },
  {
    path: `${BASE}/pipelines/:runRef`,
    component: () =>
      import("@/pages/projects/[id]/environments/[environmentId]/pipelines/[runRef].vue"),
    meta: { layout: "default", fullBleed: true },
  },
  {
    path: `${BASE}/records`,
    component: () =>
      import("@/pages/projects/[id]/environments/[environmentId]/records/index.vue"),
    meta: { layout: "default", fullBleed: true },
  },
  {
    path: `${BASE}/records/detail`,
    component: () =>
      import("@/pages/projects/[id]/environments/[environmentId]/records/detail.vue"),
    meta: { layout: "default", fullBleed: true },
  },
  {
    path: `${BASE}/traces`,
    component: () =>
      import("@/pages/projects/[id]/environments/[environmentId]/traces/index.vue"),
    meta: { layout: "default", fullBleed: true },
  },
  {
    // Old link of one trace: it opens in the split of the explorer (`#span-<ref>` becomes `span`).
    path: `${BASE}/traces/:traceRef`,
    redirect: (to) => {
      const span = to.hash.startsWith("#span-") ? to.hash.slice(6) : undefined;
      return {
        path: to.path.replace(/\/traces\/[^/]+$/, "/traces"),
        query: {
          ...(span === undefined ? {} : { span }),
          ...to.query,
          trace: String(to.params.traceRef),
        },
        hash: "",
      };
    },
  },
  {
    path: `${BASE}/turns/:turnRef`,
    component: () =>
      import("@/pages/projects/[id]/environments/[environmentId]/turns/[turnRef].vue"),
    meta: { layout: "default", fullBleed: true },
  },
];
