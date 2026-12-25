<script setup lang="ts">
/**
 * One pipeline run, step first: the step graph fills the screen, and a panel under it holds what the run
 * generated, its executions and its spans. What the reader picks in the panel changes what the graph
 * shows (the path of an item, the items of an edge, a step filter), and the picks live in the URL.
 */
import { usePageEscape } from "@/composables/usePageEscape";
import PanelEmpty from "@/components/views/PanelEmpty.vue";
import EdgePage from "@/components/app/EdgePage.vue";
import { ChevronLeft, CircleCheck, CircleX, Hourglass } from "@lucide/vue";
import { useQuery } from "@tanstack/vue-query";
import { useMediaQuery, useTitle } from "@vueuse/core";
import { computed, nextTick, ref } from "vue";
import { RouterLink, useRoute, type LocationQueryRaw } from "vue-router";
import { displayName } from "#shared/display-name";
import QueryState from "@/components/app/QueryState.vue";
import CopyId from "@/components/app/CopyId.vue";
import AlertLine from "@/components/views/AlertLine.vue";
import EnvironmentGate from "@/components/views/EnvironmentGate.vue";
import ChipGroup from "@/components/views/ChipGroup.vue";
import PipelineSteps from "@/components/views/PipelineSteps.vue";
import ResizableDock from "@/components/views/ResizableDock.vue";
import RunGraphLegend from "@/components/views/RunGraphLegend.vue";
import RunItemsList from "@/components/views/RunItemsList.vue";
import RunPathStrip from "@/components/views/RunPathStrip.vue";
import RunSpansPanel from "@/components/views/RunSpansPanel.vue";
import RunStepGraph from "@/components/views/RunStepGraph.vue";
import ViewError from "@/components/views/ViewError.vue";
import { Skeleton } from "@/components/ui/skeleton";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import {
  pageFailure,
  useEnvironmentView,
} from "@/composables/useEnvironmentView";
import {
  isSamePick,
  PANEL_TABS,
  useRunPageState,
  type PanelTab,
} from "@/composables/useRunPageState";
import { useRunItems } from "@/composables/useRunItems";
import { isAbort, isNotFound } from "@/lib/errors";
import { formatDateTime, formatSpan, plural } from "@/lib/format";
import { motionVars } from "@/lib/canvas-motion";
import { countsText, STEP_VIEWS, type StepsView } from "@/lib/pipeline-steps";
import { EXPAND_MAX, itemsLabel, projectRun } from "@/lib/run-graph";
import LedgerSeqLink from "@/components/ledger/LedgerSeqLink.vue";
import { spanTo } from "@/lib/trace-links";
import ViewHeader from "@/components/views/ViewHeader.vue";
import {
  getPipelineRunGraphOptions,
  getPipelineRunItemPathOptions,
  getPipelineRunOptions,
  listPipelineRunItemsOptions,
} from "@/generated/api/@tanstack/vue-query.gen";
import type { AnalyticsRunItem as RunItem } from "@/generated/api/types.gen";

const STEP_VIEW_LABELS: Record<StepsView, string> = {
  name: "By step",
  worker: "By worker",
  time: "By time",
};
const TAB_LABELS: Record<PanelTab, string> = {
  data: "Generated data",
  executions: "Executions",
  spans: "Spans & runs",
};

const view = useEnvironmentView({ anySpan: true });
const route = useRoute();
const runRef = String(route.params.runRef);
const state = useRunPageState();
/**
 * The run is read once the environment has received something: before that the page waits, and an answer from then
 * would stay after the first data.
 */
const readable = computed(
  () => view.ready.value && view.state.value === "ready",
);
const reduced = useMediaQuery("(prefers-reduced-motion: reduce)");
const vars = computed(() => motionVars(reduced.value));

const {
  data: run,
  error,
  isPending,
  refetch: refresh,
} = useQuery(
  computed(() => ({
    ...getPipelineRunOptions({
      path: { environmentId: view.environmentId, runRef },
    }),
    enabled: readable.value,
  })),
);
/** A run that does not exist is a 404 of the whole page, like an unknown environment. */
const failure = pageFailure(view, error);
const failed = computed(() => error.value !== null && !isAbort(error.value));
const name = computed(() =>
  run.value === undefined
    ? "Pipeline run"
    : displayName({
        kind: "pipeline",
        sdkName: run.value.name,
        stepNames: run.value.stepNames,
        stepNameCount: run.value.stepNameCount,
        startedAt: run.value.startedAt,
      }).label,
);
useTitle(() => `${name.value} · Pipelines · ctxflow`);

const graphQuery = useQuery(
  computed(() => ({
    ...getPipelineRunGraphOptions({
      path: { environmentId: view.environmentId, runRef },
    }),
    enabled: readable.value,
  })),
);
const graph = computed(() => graphQuery.data.value);
const orderOnly = computed(
  () =>
    graph.value !== undefined &&
    graph.value.nodes.length > 0 &&
    !graph.value.edges.some((e) => e.kind === "data"),
);
/** The data edges the graph draws: the way into an edge for the keyboard. */
const flows = computed(() =>
  graph.value === undefined ? [] : projectRun(graph.value).dataEdges,
);
const services = computed(() => [
  ...new Set(
    (graph.value?.nodes ?? []).flatMap((n) =>
      n.serviceName === null ? [] : [n.serviceName],
    ),
  ),
]);

/** The data edge open in the graph, when it is one of this run's. */
const opened = computed(() => {
  const id = state.open.value;
  return id !== null &&
    graph.value?.edges.some((e) => e.id === id && e.kind === "data")
    ? id
    : null;
});
const chipsQuery = useQuery(
  computed(() => ({
    ...listPipelineRunItemsOptions({
      path: { environmentId: view.environmentId, runRef },
      query: { edge: opened.value ?? "", limit: EXPAND_MAX },
    }),
    enabled: readable.value && opened.value !== null,
  })),
);
const chips = computed<RunItem[] | null>(
  () => chipsQuery.data.value?.items ?? null,
);

const items = useRunItems(
  view.environmentId,
  runRef,
  () => ({
    kind: state.kind.value,
    step: state.step.value,
    edge: state.edge.value,
  }),
  readable,
);
const edgeText = computed(() => {
  if (state.edge.value === null) return null;
  const e = graph.value?.edges.find((x) => x.id === state.edge.value);
  if (e === undefined) return "unknown";
  const what = itemsLabel(e.items);
  const suffix = what === "" ? "" : " (" + what + ")";
  return e.from + " → " + e.to + suffix;
});
const itemTotal = computed(() =>
  items.kinds.value.reduce((n, k) => n + k.count, 0),
);

const picked = state.item;
const pathQuery = useQuery(
  computed(() => {
    const p = picked.value;
    return {
      ...getPipelineRunItemPathOptions({
        path: { environmentId: view.environmentId, runRef },
        query: {
          kind: p?.kind ?? "",
          ref: p?.ref ?? "",
          ...(p?.version == null ? {} : { version: p.version }),
        },
      }),
      enabled: readable.value && p !== null,
    };
  }),
);
const path = computed(() =>
  picked.value === null ? undefined : pathQuery.data.value,
);
/** The picked item (from a shared link, say) is not in this run: nothing to retry. */
const pathMissing = computed(
  () => pathQuery.isError.value && isNotFound(pathQuery.error.value),
);

function pick(item: RunItem): void {
  state.patch({
    item: isSamePick(picked.value, item)
      ? null
      : {
          kind: item.kind,
          ref: item.ref,
          version: item.versionKey === "" ? null : item.versionKey,
        },
  });
}
const dock = ref<{ expand: () => void } | null>(null);
const graphView = ref<{ focusEdge: (id: string) => Promise<void> } | null>(
  null,
);
function pressStep(id: string): void {
  dock.value?.expand();
  state.patch({ tab: "data", step: state.step.value === id ? null : id });
}
function pressEdge(id: string): void {
  state.patch({ open: state.open.value === id ? null : id });
}
/** A flow chosen in the list: its items open on the graph and the focus goes to its button there. */
async function openFlow(id: string): Promise<void> {
  state.patch({ open: id });
  await nextTick();
  await graphView.value?.focusEdge(id);
}
/** The panel of the edge closes: the focus goes back to the edge's button, where it opened. */
async function closeEdge(): Promise<void> {
  const id = state.open.value;
  state.patch({ open: null });
  await nextTick();
  if (id !== null) await graphView.value?.focusEdge(id);
}
/** The picked item is cleared: the focus goes to its row in the list (else to the tab), not to the page. */
async function clearItem(): Promise<void> {
  const ref = picked.value?.ref;
  state.patch({ item: null });
  await nextTick();
  const row =
    ref === undefined
      ? null
      : [...document.querySelectorAll<HTMLElement>('[data-testid="item-row"]')]
          .find((r) => r.dataset.ref === ref)
          ?.querySelector<HTMLElement>('[data-testid="item-pick"]');
  (
    row ??
    document.querySelector<HTMLElement>('[role="tab"][data-state="active"]')
  )?.focus();
}
function showEdge(id: string): void {
  dock.value?.expand();
  state.patch({ tab: "data", edge: id, kind: null, step: null });
}
usePageEscape(() => {
  if (opened.value !== null) void closeEdge();
  else if (picked.value !== null) void clearItem();
});

/** The view of the steps, in the URL (`steps`); by step name when absent or not one of them. */
const stepsView = computed<StepsView>(
  () => STEP_VIEWS.find((v) => v === route.query.steps) ?? "name",
);
const stepsQuery = (id: StepsView): LocationQueryRaw => ({
  ...route.query,
  steps: id === "name" ? undefined : id,
});
const stepViewTabs = computed(() =>
  STEP_VIEWS.map((id) => ({
    id,
    label: STEP_VIEW_LABELS[id],
    to: { query: stepsQuery(id) },
  })),
);

const turnTo = (ref: string): string => view.pathOf(`turns/${ref}`);
const runTo = (ref: string): string =>
  view.pathOf(`pipelines/${encodeURIComponent(ref)}`);

/** A failed step no later attempt took over: the one alert of the page. */
const unretried = computed(
  () =>
    run.value?.steps.find((s) => s.status === "failed" && !s.superseded) ??
    null,
);
const duration = computed(() =>
  run.value === undefined
    ? null
    : formatSpan(run.value.startedAt, run.value.endedAt),
);
/** `1 step failed · 1 retry`: the steps that stay failed, apart from the attempts that were retried. */
function failedWord(failedSteps: number, retried: number): string {
  const parts = [
    failedSteps > 0 ? `${plural(failedSteps, "step")} failed` : "failed",
    retried > 0 ? plural(retried, "retry", "retries") : null,
  ];
  return parts.filter((p) => p !== null).join(" · ");
}
const status = computed(() => {
  const r = run.value;
  if (r === undefined) return null;
  if (r.status === "failed")
    return {
      icon: CircleX,
      tone: "text-destructive",
      word: failedWord(r.failedSteps, r.retriedSteps),
    };
  if (r.open)
    return { icon: Hourglass, tone: "text-muted-foreground", word: "open" };
  return { icon: CircleCheck, tone: "text-success", word: "ok" };
});
const tabCount = (tab: PanelTab): number | null => {
  const r = run.value;
  if (tab === "data") return items.pending.value ? null : itemTotal.value;
  if (r === undefined) return null;
  return tab === "executions" ? r.stepCount : r.traceCount + r.children.length;
};
function setTab(tab: string | number): void {
  const next = PANEL_TABS.find((t) => t === tab);
  if (next !== undefined) state.patch({ tab: next });
}
</script>

<template>
  <QueryState
    page
    :pending="view.pending.value || (readable && isPending)"
    :error="failure"
    @retry="view.reload()"
  >
    <template #loading>
      <EdgePage class="gap-3 p-3 sm:p-4" data-testid="run-loading">
        <Skeleton class="h-7 w-2/5" />
        <Skeleton class="h-[60svh] w-full lg:h-auto lg:min-h-0 lg:flex-1" />
        <Skeleton class="h-44 w-full" />
      </EdgePage>
    </template>
    <EdgePage workspace class="overflow-auto">
      <EnvironmentGate
        :state="view.state.value"
        :caps="view.caps.value"
        :keys-href="view.keysHref"
        :keys="view.keys.value"
        @check="view.recheck"
      >
        <ViewError
          v-if="failed"
          class="m-4"
          what="the pipeline run"
          @retry="refresh()"
        />
        <div
          v-else-if="run"
          class="flex min-h-0 flex-1 flex-col"
          :style="vars"
          data-testid="pipeline-run"
        >
          <ViewHeader :title="name" />
          <header
            class="flex shrink-0 flex-col gap-1 border-b border-border px-3 pt-2.5 pb-2 sm:px-4"
          >
            <div class="flex flex-wrap items-center gap-x-3 gap-y-1">
              <RouterLink
                :to="view.pathOf('pipelines')"
                class="inline-flex items-center gap-0.5 rounded-sm text-sm text-muted-foreground outline-none hover:text-foreground focus-visible:ring-3 focus-visible:ring-ring/50"
                data-testid="back-to-pipelines"
              >
                <ChevronLeft class="size-4" /> Pipelines
              </RouterLink>
              <span
                v-if="status"
                :class="['inline-flex items-center gap-1 text-sm', status.tone]"
                data-testid="run-status"
              >
                <component
                  :is="status.icon"
                  class="size-4"
                  aria-hidden="true"
                />
                {{ status.word }}
              </span>
              <RunGraphLegend
                v-if="graph && graph.nodes.length > 0"
                class="lg:ml-auto"
                :flows="flows"
                @press="openFlow"
              />
            </div>
            <p
              class="flex flex-wrap items-center gap-x-2 text-[13px] text-muted-foreground"
              data-testid="run-facts"
            >
              <span>Started {{ formatDateTime(run.startedAt) }}</span>
              <span v-if="duration">· {{ duration }}</span>
              <span
                >· {{ run.stepNameCount }}
                {{ run.stepNameCount === 1 ? "step" : "steps" }}</span
              >
              <span
                >· {{ run.stepCount }}
                {{ run.stepCount === 1 ? "execution" : "executions" }}</span
              >
              <span v-if="run.traceCount > 0"
                >· {{ run.traceCount }}
                {{ run.traceCount === 1 ? "trace" : "traces" }}</span
              >
              <span v-if="services.length > 0" data-testid="run-service"
                >· {{ services.join(", ") }}</span
              >
              <span v-if="run.parentRef !== null"
                >· child of
                <RouterLink
                  :to="runTo(run.parentRef)"
                  class="text-primary underline-offset-2 hover:underline"
                  data-testid="run-parent"
                  >{{ run.parentName ?? "the parent run" }}</RouterLink
                ></span
              >
              <span class="inline-flex items-center gap-1"
                >· id <CopyId :value="run.ref" label="run id" testid="run-id"
              /></span>
            </p>
          </header>
          <div
            v-if="unretried || run.runErrors.length > 0"
            class="flex shrink-0 flex-col gap-1.5 border-b border-border px-3 py-2 sm:px-4"
          >
            <AlertLine v-if="unretried" tone="failed">
              Step
              {{ displayName({ kind: "step", name: unretried.name }).label }}
              failed<template v-if="unretried.attempt !== null">
                (attempt {{ unretried.attempt }})</template
              >
              and was not retried<template v-if="countsText(unretried.inputs)">
                · took {{ countsText(unretried.inputs) }}</template
              >.<template v-if="unretried.notThroughCount > 0"
                >{{ " "
                }}<span data-testid="alert-not-through">
                  {{ unretried.notThroughCount }}
                  {{ unretried.notThroughCount === 1 ? "input" : "inputs" }} did
                  not get through.</span
                ></template
              >
            </AlertLine>
            <AlertLine
              v-if="run.runErrors.length > 0"
              tone="failed"
              data-testid="alert-run-error"
            >
              An error was raised in the run outside a step<template
                v-if="run.runErrors[0]?.type"
                >: {{ run.runErrors[0].type }}</template
              ><template v-if="run.runErrors[0]?.message">
                · {{ run.runErrors[0].message }}</template
              ><template v-if="run.runErrors.length > 1">
                (and {{ run.runErrors.length - 1 }} more)</template
              >.
              <RouterLink
                v-if="run.runErrors[0]"
                :to="spanTo(view.pathOf, run.runErrors[0].span)"
                class="underline underline-offset-2"
                data-testid="run-error-span"
                >View the span</RouterLink
              >
              <LedgerSeqLink
                v-if="run.runErrors[0]"
                :seq="run.runErrors[0].span.ledgerSeq"
                testid="run-error-ledger-link"
              />
            </AlertLine>
          </div>

          <section
            class="relative flex h-[62svh] min-h-80 flex-col lg:h-auto lg:min-h-0 lg:flex-1 [&_.fc-root]:rounded-none [&_.fc-root]:border-0"
            aria-label="Step graph"
            data-testid="run-graph"
          >
            <ViewError
              v-if="graphQuery.error.value"
              what="the graph"
              @retry="void graphQuery.refetch()"
            />
            <Skeleton
              v-else-if="graph === undefined"
              class="min-h-0 flex-1"
              data-testid="run-graph-loading"
            />
            <p
              v-else-if="graph.nodes.length === 0"
              class="flex min-h-0 flex-1 items-center justify-center rounded-lg border border-dashed border-border text-sm text-muted-foreground"
              data-testid="run-graph-empty"
            >
              This run has no steps.
            </p>
            <template v-else>
              <div
                class="pointer-events-none absolute inset-x-4 top-2 z-10 flex flex-col items-start gap-1.5 sm:inset-x-5"
              >
                <p
                  v-if="graph.truncated || orderOnly"
                  class="max-w-md rounded-md border border-border bg-card/90 px-2.5 py-1 text-xs text-muted-foreground backdrop-blur"
                  data-testid="run-graph-note"
                >
                  <span v-if="graph.truncated" class="text-warning"
                    >Partial graph: the run has more steps or writes than this
                    read covers.
                  </span>
                  <span v-if="orderOnly"
                    >No data flows between these steps, so the graph shows only
                    the order they ran in.</span
                  >
                </p>
              </div>
              <RunStepGraph
                ref="graphView"
                :graph="graph"
                :expanded="opened"
                :chips="chips"
                :step-filter="state.step.value"
                :picked="picked"
                :path="path ?? null"
                @press-step="pressStep"
                @press-edge="pressEdge"
                @close-edge="closeEdge()"
                @more="showEdge"
                @pick="pick"
              />
            </template>
          </section>

          <Tabs
            :model-value="state.tab.value"
            class="contents"
            @update:model-value="setTab"
          >
            <ResizableDock
              ref="dock"
              storage-key="ctxflow.run-panel"
              label="Run details"
            >
              <template #top>
                <RunPathStrip
                  v-if="picked"
                  :picked="picked"
                  :path="path"
                  :graph="graph"
                  :pending="pathQuery.isPending.value"
                  :error="pathQuery.isError.value && !pathMissing"
                  :missing="pathMissing"
                  @clear="clearItem()"
                  @retry="void pathQuery.refetch()"
                />
              </template>
              <template #header>
                <TabsList
                  variant="underline"
                  class="h-11"
                  aria-label="Run details"
                >
                  <TabsTrigger
                    v-for="t in PANEL_TABS"
                    :key="t"
                    :value="t"
                    :data-testid="`panel-tab-${t}`"
                  >
                    {{ TAB_LABELS[t] }}
                    <span
                      v-if="tabCount(t) !== null"
                      class="tabular-nums text-muted-foreground"
                      >{{ tabCount(t) }}</span
                    >
                  </TabsTrigger>
                </TabsList>
              </template>
              <TabsContent value="data" class="rv-in">
                <RunItemsList
                  :kinds="items.kinds.value"
                  :items="items.items.value"
                  :pending="items.pending.value"
                  :error="items.error.value !== null"
                  :has-more="items.hasMore.value"
                  :loading-more="items.loadingMore.value"
                  :stale="items.stale.value"
                  :truncated="
                    items.truncated.value || (graph?.truncated ?? false)
                  "
                  :kind="state.kind.value"
                  :step="state.step.value"
                  :edge-text="edgeText"
                  :picked="picked"
                  :no-data="orderOnly"
                  @set-kind="state.patch({ kind: $event })"
                  @clear-step="state.patch({ step: null })"
                  @clear-edge="state.patch({ edge: null })"
                  @pick="pick"
                  @load-more="items.loadMore()"
                  @retry="items.refetch()"
                />
              </TabsContent>
              <TabsContent value="executions" class="rv-in">
                <div class="flex flex-col gap-2 pt-1" data-testid="run-steps">
                  <ChipGroup
                    wrap
                    :options="stepViewTabs"
                    :current="stepsView"
                    label="Steps view"
                    testid="steps-view"
                    item-testid="steps-view-"
                  />
                  <PipelineSteps
                    v-if="run.steps.length > 0"
                    :steps="run.steps"
                    :steps-truncated="run.stepsTruncated"
                    :turn-to="turnTo"
                    :view="stepsView"
                  />
                  <PanelEmpty v-else class="m-0">
                    This run has no steps.
                  </PanelEmpty>
                </div>
              </TabsContent>
              <TabsContent value="spans" class="rv-in">
                <RunSpansPanel :run="run" />
              </TabsContent>
            </ResizableDock>
          </Tabs>
        </div>
      </EnvironmentGate>
    </EdgePage>
  </QueryState>
</template>

<style>
/* Motion of the run page: opacity and transform only, at the pace of the canvas, and none when reduced. */
.rv-in {
  animation: rv-in var(--fc-appear, 140ms) ease-out backwards;
}
.rv-fade {
  animation: rv-fade var(--fc-appear, 140ms) ease-out backwards;
}
@keyframes rv-in {
  from {
    opacity: 0;
    transform: translateY(4px);
  }
}
@keyframes rv-fade {
  from {
    opacity: 0;
  }
}
@media (prefers-reduced-motion: reduce) {
  .rv-in,
  .rv-fade {
    animation: none;
  }
}
</style>
