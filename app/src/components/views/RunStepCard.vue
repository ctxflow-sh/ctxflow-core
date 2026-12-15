<script setup lang="ts">
/** The content of a step on the graph: its name, how many times it ran, how long, and whether it failed. The header of a box that holds other steps. */
import { CircleCheck, CircleX, Hourglass, OctagonMinus } from "@lucide/vue";
import { computed } from "vue";
import { formatSpan } from "@/lib/format";
import type { RunStepNode } from "@/lib/run-graph";

const props = defineProps<{
  node: RunStepNode;
  /** The step holds other steps: only a header is drawn. */
  container: boolean;
  /** Kind of the item whose path stops at this step; null when none does. */
  endKind: string | null;
}>();

const step = computed(() => props.node.step);
const icon = computed(() => {
  if (step.value.status === "failed") return CircleX;
  return step.value.endedAt === null ? Hourglass : CircleCheck;
});
const tone = computed(() => {
  if (step.value.status === "failed") return "text-destructive";
  return step.value.endedAt === null ? "text-muted-foreground" : "text-success";
});
const meta = computed(() => {
  const s = step.value;
  const span = formatSpan(s.startedAt || null, s.endedAt);
  return [`×${s.executions}`, s.failed > 0 ? `${s.failed} failed` : null, span]
    .filter((x) => x !== null)
    .join(" · ");
});
</script>

<template>
  <span class="contents">
    <span
      v-if="endKind !== null"
      class="absolute -top-2.5 right-2 inline-flex items-center gap-1 rounded-full border border-warning bg-card px-1.5 text-[10px] font-medium text-warning"
      data-testid="graph-end"
      :data-kind="endKind"
    >
      <OctagonMinus class="size-3" aria-hidden="true" />
      stops here
    </span>
    <span
      :class="[
        'flex min-w-0 items-center gap-1.5',
        container ? 'text-[13px]' : 'text-[14px]',
      ]"
    >
      <component
        :is="icon"
        :class="['size-3.5 shrink-0', tone]"
        aria-hidden="true"
      />
      <span class="min-w-0 truncate font-medium" aria-hidden="true">{{
        step.name
      }}</span>
      <span
        v-if="container"
        class="shrink-0 text-[12px] text-muted-foreground"
        aria-hidden="true"
        >{{ meta }}</span
      >
    </span>
    <span
      v-if="!container"
      :class="[
        'truncate text-[12px]',
        step.status === 'failed' ? 'text-destructive' : 'text-muted-foreground',
      ]"
      aria-hidden="true"
      >{{ meta }}</span
    >
  </span>
</template>
