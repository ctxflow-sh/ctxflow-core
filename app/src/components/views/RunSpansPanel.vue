<script setup lang="ts">
/** The spans of a run: the traces its steps ran in, the errors raised outside a step and the child runs, each a link. */
import { RouterLink } from "vue-router";
import { displayName } from "#shared/display-name";
import { useEnvPathOf } from "@/composables/useEnvPathOf";
import { computed } from "vue";
import LedgerSeqLink from "@/components/ledger/LedgerSeqLink.vue";
import { spanTo, traceTo } from "@/lib/trace-links";
import type { AnalyticsPipelineRunDetail as PipelineRunDetail } from "@/generated/api/types.gen";

const props = defineProps<{ run: PipelineRunDetail }>();
const pathOf = useEnvPathOf();
const runTo = (ref: string): string =>
  pathOf(`pipelines/${encodeURIComponent(ref)}`);

/** The traces the steps ran in, in the order of the first step, with how many steps each holds. */
const traces = computed(() => {
  const by = new Map<string, { traceRef: string; steps: number }>();
  for (const s of props.run.steps) {
    const t = by.get(s.span.traceRef) ?? {
      traceRef: s.span.traceRef,
      steps: 0,
    };
    t.steps += 1;
    by.set(s.span.traceRef, t);
  }
  return [...by.values()];
});
const childName = (c: PipelineRunDetail["children"][number]): string =>
  displayName({
    kind: "pipeline",
    sdkName: c.name,
    stepNames: c.stepNames,
    stepNameCount: c.stepNameCount,
    startedAt: c.startedAt,
  }).label;
const childState = (c: PipelineRunDetail["children"][number]): string => {
  if (c.status === "failed")
    return c.failedSteps > 0 ? `${c.failedSteps} failed` : "failed";
  return c.open ? "open" : "ok";
};
</script>

<template>
  <div class="flex flex-col gap-4 pt-1" data-testid="run-spans">
    <section data-testid="run-traces">
      <h2 class="mb-1 text-sm font-medium">Traces</h2>
      <p v-if="traces.length === 0" class="text-sm text-muted-foreground">
        No step of this run is in a trace.
      </p>
      <ul
        v-else
        class="divide-y divide-border rounded-lg border border-border bg-card"
      >
        <li
          v-for="t in traces"
          :key="t.traceRef"
          class="flex items-center gap-2 px-4 py-2 text-sm"
        >
          <RouterLink
            :to="traceTo(pathOf, t.traceRef)"
            class="font-mono text-[13px] text-primary underline-offset-2 hover:underline"
            data-testid="run-trace"
            >{{ t.traceRef.slice(0, 12) }}</RouterLink
          >
          <span class="text-muted-foreground"
            >{{ t.steps }} {{ t.steps === 1 ? "step" : "steps" }}</span
          >
        </li>
      </ul>
      <p v-if="run.stepsTruncated" class="mt-1 text-xs text-warning">
        Partial: the run has more steps than the list holds.
      </p>
    </section>
    <section v-if="run.runErrors.length > 0" data-testid="run-errors">
      <h2 class="mb-1 text-sm font-medium">Errors outside a step</h2>
      <ul
        class="divide-y divide-border rounded-lg border border-border bg-card"
      >
        <li
          v-for="(e, k) in run.runErrors"
          :key="k"
          class="flex flex-wrap items-center gap-2 px-4 py-2 text-sm"
        >
          <span class="text-destructive">{{ e.type ?? "Error" }}</span>
          <span v-if="e.message" class="text-muted-foreground">{{
            e.message
          }}</span>
          <RouterLink
            :to="spanTo(pathOf, e.span)"
            class="text-primary underline-offset-2 hover:underline"
            data-testid="run-errors-span"
            >View the span</RouterLink
          >
          <LedgerSeqLink :seq="e.span.ledgerSeq" testid="run-errors-ledger" />
        </li>
      </ul>
    </section>
    <section v-if="run.children.length > 0" data-testid="run-children">
      <h2 class="mb-1 text-sm font-medium">Child runs</h2>
      <ul
        class="divide-y divide-border rounded-lg border border-border bg-card"
      >
        <li v-for="c in run.children" :key="c.ref" class="px-4 py-2 text-sm">
          <RouterLink
            :to="runTo(c.ref)"
            class="text-primary underline-offset-2 hover:underline"
            data-testid="run-child"
            >{{ childName(c) }}</RouterLink
          >
          <span class="ml-2 text-muted-foreground">{{ childState(c) }}</span>
        </li>
      </ul>
    </section>
  </div>
</template>
