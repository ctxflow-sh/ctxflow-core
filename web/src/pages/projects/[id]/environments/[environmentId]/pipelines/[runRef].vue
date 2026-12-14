<script setup lang="ts">
/** One pipeline run: the graph of what came of it, down to the turns that received it, and below it its steps in the view the reader chose. */
import { ChevronLeft, CircleCheck, CircleX, Hourglass } from "@lucide/vue";
import { useQuery } from "@tanstack/vue-query";
import { useTitle } from "@vueuse/core";
import { computed, ref } from "vue";
import { RouterLink, useRoute, type LocationQueryRaw } from "vue-router";
import type { PipelineRunDetail } from "#shared/pipelines";
import { displayName } from "#shared/display-name";
import QueryState from "@/components/app/QueryState.vue";
import CopyId from "@/components/app/CopyId.vue";
import AlertLine from "@/components/views/AlertLine.vue";
import EnvironmentGate from "@/components/views/EnvironmentGate.vue";
import LinkTabs from "@/components/views/LinkTabs.vue";
import PipelineSteps from "@/components/views/PipelineSteps.vue";
import ProvenanceGraph from "@/components/views/ProvenanceGraph.vue";
import type { ProvenanceStart } from "@/composables/useProvenanceGraph";
import ViewError from "@/components/views/ViewError.vue";
import { Skeleton } from "@/components/ui/skeleton";
import { useEnvironmentView } from "@/composables/useEnvironmentView";
import { useProvenanceGraph } from "@/composables/useProvenanceGraph";
import { isAbort, isNotFound } from "@/lib/errors";
import { orpc } from "@/lib/orpc";
import { formatDateTime, formatSpan } from "@/lib/format";
import { countsText, STEP_VIEWS, type StepsView } from "@/lib/pipeline-steps";
import { spanTo } from "@/lib/trace-links";

const STEP_VIEW_LABELS: Record<StepsView, string> = {
  name: "By step",
  worker: "By worker",
  time: "By time",
};

const view = useEnvironmentView();
const route = useRoute();
const runRef = String(route.params.runRef);
const {
  data: run,
  error,
  isPending,
  refetch: refresh,
} = useQuery(
  computed(() => ({
    ...orpc.envActivity.pipelines.get.queryOptions({
      input: { environmentId: view.environmentId, runRef },
    }),
    enabled: view.ready.value,
  })),
);
/** A run that does not exist is a 404 of the whole page, like an unknown environment. */
const failure = computed<unknown>(
  () => view.error.value ?? (isNotFound(error.value) ? error.value : null),
);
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

/** The run's graph: forward, down to the turns. */
const base = ref<ProvenanceStart | null>({ start: "run", run: runRef });
const chain = useProvenanceGraph(view.environmentId, base, "forward");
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
const status = computed(() => {
  const r = run.value;
  if (r === undefined) return null;
  if (r.status === "failed")
    return {
      icon: CircleX,
      tone: "text-destructive",
      word: r.failedSteps > 0 ? `${r.failedSteps} failed` : "failed",
    };
  if (r.open)
    return { icon: Hourglass, tone: "text-muted-foreground", word: "open" };
  return { icon: CircleCheck, tone: "text-success", word: "ok" };
});
const childName = (c: PipelineRunDetail["children"][number]): string =>
  displayName({
    kind: "pipeline",
    sdkName: c.name,
    stepNames: c.stepNames,
    stepNameCount: c.stepNameCount,
    startedAt: c.startedAt,
  }).label;
</script>

<template>
  <QueryState
    :pending="view.pending.value || (view.ready.value && isPending)"
    :error="failure"
    @retry="view.reload()"
  >
    <div class="mx-auto max-w-5xl pb-16">
      <RouterLink
        :to="view.pathOf('pipelines')"
        class="mb-3 inline-flex items-center gap-1 text-sm text-muted-foreground hover:text-foreground"
        data-testid="back-to-pipelines"
      >
        <ChevronLeft class="size-4" /> Pipelines
      </RouterLink>
      <EnvironmentGate
        :state="view.state.value"
        :caps="view.caps.value"
        :keys-href="view.keysHref"
        :keys="view.keys.value"
        @check="view.recheck"
      >
        <ViewError v-if="failed" what="the pipeline run" @retry="refresh()" />
        <div
          v-else-if="run"
          class="flex flex-col gap-4"
          data-testid="pipeline-run"
        >
          <header class="flex flex-col gap-1">
            <div
              class="flex flex-wrap items-center justify-between gap-x-4 gap-y-1"
            >
              <h1
                class="text-2xl font-semibold tracking-[-0.02em]"
                data-testid="view-title"
              >
                {{ name }}
              </h1>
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
            </div>
            <p
              class="flex flex-wrap items-center gap-x-2 text-sm text-muted-foreground"
            >
              <span>Started {{ formatDateTime(run.startedAt) }}</span>
              <span v-if="duration">· {{ duration }}</span>
              <span
                >· {{ run.stepCount }}
                {{ run.stepCount === 1 ? "step" : "steps" }}</span
              >
              <span v-if="run.traceCount > 0"
                >· {{ run.traceCount }}
                {{ run.traceCount === 1 ? "trace" : "traces" }}</span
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
          </AlertLine>
          <section class="flex flex-col gap-2" data-testid="run-graph">
            <h2 class="text-sm font-medium">Graph</h2>
            <ViewError
              v-if="chain.error.value"
              what="the graph"
              @retry="chain.load()"
            />
            <div
              v-else-if="chain.graph.value === null"
              class="flex flex-col gap-2"
              data-testid="provenance-loading"
            >
              <Skeleton class="h-6 w-1/2" />
              <Skeleton class="h-40 w-full" />
            </div>
            <ProvenanceGraph
              v-else
              :graph="chain.graph.value"
              :turn-to="turnTo"
              :run-to="runTo"
              :chain="chain"
              hide-steps
            />
          </section>
          <section class="flex flex-col gap-2" data-testid="run-steps">
            <div class="flex flex-wrap items-center justify-between gap-2">
              <h2 class="text-sm font-medium">Steps</h2>
              <LinkTabs
                :tabs="stepViewTabs"
                :current="stepsView"
                label="Steps view"
                testid="steps-view"
                item-testid="steps-view-"
              />
            </div>
            <PipelineSteps
              v-if="run.steps.length > 0"
              :steps="run.steps"
              :steps-truncated="run.stepsTruncated"
              :turn-to="turnTo"
              :view="stepsView"
            />
            <p
              v-else
              class="rounded-lg border border-dashed border-border p-6 text-sm text-muted-foreground"
            >
              This run has no steps.
            </p>
          </section>
          <section v-if="run.children.length > 0" data-testid="run-children">
            <h2 class="mb-1 text-sm font-medium">Child runs</h2>
            <ul
              class="divide-y divide-border rounded-lg border border-border bg-card"
            >
              <li
                v-for="c in run.children"
                :key="c.ref"
                class="px-4 py-2 text-sm"
              >
                <RouterLink
                  :to="runTo(c.ref)"
                  class="text-primary underline-offset-2 hover:underline"
                  data-testid="run-child"
                  >{{ childName(c) }}</RouterLink
                >
                <span class="ml-2 text-muted-foreground">{{
                  c.status === "failed"
                    ? c.failedSteps > 0
                      ? `${c.failedSteps} failed`
                      : "failed"
                    : c.open
                      ? "open"
                      : "ok"
                }}</span>
              </li>
            </ul>
          </section>
        </div>
      </EnvironmentGate>
    </div>
  </QueryState>
</template>
