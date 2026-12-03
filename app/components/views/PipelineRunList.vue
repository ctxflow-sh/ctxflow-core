<script setup lang="ts">
/**
 * Pipeline runs as rows people can read (7-3, design 06): the name is the row link; the parent, the
 * traces and "run of a trace" are secondary text; then start, duration, steps and status (icon and
 * word). A table on desktop, a card per run on mobile, as the conversations list.
 */
import { CircleCheck, CircleX, Hourglass } from "@lucide/vue";
import type { RouteLocationRaw } from "vue-router";
import type { PipelineRunSummary } from "#shared/pipelines";
import { displayName } from "#shared/display-name";
import { formatDateTime, formatSeconds } from "@/lib/format";

defineProps<{
  rows: PipelineRunSummary[];
  rowTo: (row: PipelineRunSummary) => RouteLocationRaw;
}>();

const nameOf = (r: PipelineRunSummary) =>
  displayName({
    kind: "pipeline",
    sdkName: r.name,
    stepNames: r.stepNames,
    stepNameCount: r.stepNameCount,
    startedAt: r.startedAt,
  });
const duration = (r: PipelineRunSummary): string =>
  r.open || r.endedAt === null
    ? "open"
    : formatSeconds((Date.parse(r.endedAt) - Date.parse(r.startedAt)) / 1000);
/** Failed wins over open: a failed step is what the reader needs first. */
function statusOf(r: PipelineRunSummary) {
  if (r.status === "failed") {
    return {
      icon: CircleX,
      tone: "text-destructive",
      word: `${r.failedSteps} failed`,
      key: "failed",
    };
  }
  if (r.open) {
    return {
      icon: Hourglass,
      tone: "text-muted-foreground",
      word: "open",
      key: "open",
    };
  }
  return { icon: CircleCheck, tone: "text-success", word: "ok", key: "ok" };
}
function secondary(r: PipelineRunSummary): string {
  const traces = r.traceCount === 1 ? "trace" : "traces";
  const parts = [
    r.parentName === null ? null : `child of ${r.parentName}`,
    r.kind === "trace" ? "run of a trace" : null,
    r.traceCount > 0 ? `${r.traceCount} ${traces}` : null,
  ];
  return parts.filter((p) => p !== null).join(" · ");
}
</script>

<template>
  <div
    class="overflow-hidden rounded-lg border border-border bg-card"
    data-testid="pipeline-list"
  >
    <div
      class="hidden grid-cols-[minmax(0,1fr)_9rem_6rem_4rem_8rem] gap-4 border-b border-border px-4 py-2.5 text-xs font-medium text-muted-foreground md:grid"
    >
      <span>Run</span><span>Started</span><span>Duration</span
      ><span class="text-right">Steps</span><span>Status</span>
    </div>
    <ul class="divide-y divide-border">
      <li
        v-for="r in rows"
        :key="r.ref"
        class="group relative grid grid-cols-[minmax(0,1fr)_auto] gap-x-3 gap-y-1.5 px-4 py-3 transition-colors hover:bg-accent/30 md:grid-cols-[minmax(0,1fr)_9rem_6rem_4rem_8rem] md:items-center md:gap-4 md:py-2"
        data-testid="pipeline-row"
        :data-run-ref="r.ref"
        :data-kind="r.kind"
        :data-status="statusOf(r).key"
      >
        <div class="flex min-w-0 flex-col">
          <NuxtLink
            :to="rowTo(r)"
            class="line-clamp-2 font-medium break-words outline-none after:absolute after:inset-0 focus-visible:underline"
            :class="
              nameOf(r).origin === 'derived' ? 'text-muted-foreground' : ''
            "
            data-testid="pipeline-link"
          >
            <span data-testid="pipeline-name" :data-origin="nameOf(r).origin">{{
              nameOf(r).label
            }}</span>
          </NuxtLink>
          <span
            v-if="secondary(r) !== ''"
            class="truncate text-sm text-muted-foreground"
            data-testid="pipeline-secondary"
            >{{ secondary(r) }}</span
          >
        </div>
        <span
          class="text-right text-sm text-muted-foreground tabular-nums md:text-left"
          >{{ formatDateTime(r.startedAt) }}</span
        >
        <span
          class="hidden text-sm text-muted-foreground tabular-nums md:block"
          >{{ duration(r) }}</span
        >
        <span class="hidden text-right text-sm tabular-nums md:block">{{
          r.stepCount
        }}</span>
        <span
          :class="[
            'inline-flex flex-wrap items-center gap-x-1 text-sm',
            statusOf(r).tone,
          ]"
          data-testid="pipeline-status"
        >
          <component
            :is="statusOf(r).icon"
            class="size-3.5 shrink-0"
            aria-hidden="true"
          />
          {{ statusOf(r).word }}
          <span
            v-if="r.notThrough > 0"
            class="whitespace-nowrap text-muted-foreground md:basis-full md:text-xs"
            data-testid="pipeline-not-through"
            ><span class="md:hidden" aria-hidden="true">·&nbsp;</span
            >{{ r.notThrough }} not through</span
          >
          <span class="text-muted-foreground md:hidden"
            >· {{ r.stepCount }} {{ r.stepCount === 1 ? "step" : "steps" }} ·
            {{ duration(r) }}</span
          >
        </span>
      </li>
    </ul>
  </div>
</template>
