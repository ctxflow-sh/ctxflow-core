<script setup lang="ts">
/** The content of a step on the graph: its name, how many times it ran, how long, and whether it failed. The header of a box that holds other steps. */
import { CircleCheck, CircleX, Hourglass, OctagonMinus } from "@lucide/vue";
import { computed } from "vue";
import { formatSpan } from "@/lib/format";
import GraphNodeCard from "@/components/views/GraphNodeCard.vue";
import type { RunStepNode } from "@/lib/run-graph";
import type { StateTone } from "@/lib/state-tone";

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
const tone = computed<StateTone>(() => {
  if (step.value.status === "failed") return "failed";
  return step.value.endedAt === null ? "neutral" : "ok";
});
const meta = computed(() => {
  const s = step.value;
  const span = formatSpan(s.startedAt || null, s.endedAt);
  return [
    `×${s.executions}`,
    s.failed > 0 ? `${s.failed} failed` : null,
    s.retried > 0 ? `${s.retried} retried` : null,
    span,
  ]
    .filter((x) => x !== null)
    .join(" · ");
});
</script>

<template>
  <GraphNodeCard
    :icon="icon"
    :tone="tone"
    :label="step.name"
    :sub="meta"
    :sub-failed="step.status === 'failed'"
    :container="container"
  >
    <span
      v-if="endKind !== null"
      class="absolute -top-2.5 right-2 inline-flex items-center gap-1 rounded-full border border-warning bg-card px-1.5 text-[10px] font-medium text-warning"
      data-testid="graph-end"
      :data-kind="endKind"
    >
      <OctagonMinus class="size-3" aria-hidden="true" />
      stops here
    </span>
  </GraphNodeCard>
</template>
