import type { RouteRecordRaw } from "vue-router";
import { environmentPath } from "@/lib/nav";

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
    component: () =>
      import("@/pages/projects/[id]/environments/[environmentId]/app-calls.vue"),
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
    path: `${BASE}/evals`,
    component: () =>
      import("@/pages/projects/[id]/environments/[environmentId]/evals.vue"),
    meta: { layout: "default" },
  },
  {
    path: `${BASE}/evals/evaluators`,
    component: () =>
      import("@/pages/projects/[id]/environments/[environmentId]/evals/evaluators.vue"),
    meta: { layout: "default" },
  },
  {
    path: `${BASE}/evals/runs/:runId`,
    component: () =>
      import("@/pages/projects/[id]/environments/[environmentId]/evals/runs/[runId].vue"),
    meta: { layout: "default" },
  },
  {
    path: `${BASE}/evals/queues`,
    component: () =>
      import("@/pages/projects/[id]/environments/[environmentId]/evals/queues/index.vue"),
    meta: { layout: "default" },
  },
  {
    path: `${BASE}/evals/queues/:queueId`,
    component: () =>
      import("@/pages/projects/[id]/environments/[environmentId]/evals/queues/[queueId].vue"),
    meta: { layout: "default" },
  },
  {
    // Old Keys view: the keys are a section of the environment settings.
    path: `${BASE}/keys`,
    redirect: (to) => ({
      path: environmentPath(
        String(to.params.id),
        String(to.params.environmentId),
        "settings",
      ),
      query: to.query,
      hash: "#keys",
    }),
  },
  {
    path: `${BASE}/settings`,
    component: () =>
      import("@/pages/projects/[id]/environments/[environmentId]/settings.vue"),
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
    path: `${BASE}/prompts`,
    component: () =>
      import("@/pages/projects/[id]/environments/[environmentId]/prompts/index.vue"),
    meta: { layout: "default" },
  },
  {
    path: `${BASE}/prompts/:promptId`,
    component: () =>
      import("@/pages/projects/[id]/environments/[environmentId]/prompts/[promptId]/index.vue"),
    meta: { layout: "default" },
  },
  {
    path: `${BASE}/prompts/:promptId/changes`,
    component: () =>
      import("@/pages/projects/[id]/environments/[environmentId]/prompts/[promptId]/changes.vue"),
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
    path: `${BASE}/ledger`,
    component: () =>
      import("@/pages/projects/[id]/environments/[environmentId]/ledger/index.vue"),
    meta: { layout: "default" },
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
    meta: { layout: "default" },
  },
];
