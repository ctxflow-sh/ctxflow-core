<script setup lang="ts">
/**
 * The steps of a run in the view the reader chose: one row per step name or per
 * worker (`service.name`), each with its executions, failures and retries and opening to those executions,
 * or every step flat by start time. A row of a step is `PipelineStepRow`. Never content: names, counts and states.
 */
import { ref, computed, useId } from "vue";
import { ChevronRight } from "@lucide/vue";
import { displayName } from "#shared/display-name";
import PipelineStepRow from "@/components/views/PipelineStepRow.vue";
import { plural } from "@/lib/format";
import { groupSteps, type StepsView } from "@/lib/pipeline-steps";
import type { AnalyticsStepView as StepView } from "@/generated/api/types.gen";

const props = defineProps<{
  steps: StepView[];
  stepsTruncated: boolean;
  turnTo: (turnRef: string) => string;
  view: StepsView;
}>();

const groups = computed(() =>
  props.view === "time" ? [] : groupSteps(props.steps, props.view),
);
const open = ref(new Set<string>());
function toggle(key: string): void {
  const next = new Set(open.value);
  if (next.has(key)) next.delete(key);
  else next.add(key);
  open.value = next;
}
const uid = useId();
const bodyId = (key: string): string => `step-group-${uid}-${key}`;
function labelOf(key: string): string {
  if (props.view === "name")
    return displayName({ kind: "step", name: key }).label;
  return key === "" ? "No service name" : key;
}
</script>

<template>
  <div data-testid="pipeline-steps" :data-view="view">
    <ol
      v-if="view === 'time'"
      class="divide-y divide-border rounded-lg border border-border bg-card"
      data-testid="steps-flat"
    >
      <PipelineStepRow
        v-for="s in steps"
        :key="`${s.traceId}:${s.spanId}`"
        :step="s"
        :turn-to="turnTo"
      />
    </ol>
    <ul
      v-else
      class="divide-y divide-border rounded-lg border border-border bg-card"
      data-testid="step-groups"
    >
      <li
        v-for="g in groups"
        :key="g.key"
        data-testid="step-group"
        :data-group-key="g.key"
      >
        <button
          type="button"
          class="flex w-full flex-wrap items-center gap-x-4 gap-y-1 px-3 py-2.5 text-left outline-none hover:bg-accent/30 focus-visible:bg-accent/40 sm:px-4"
          :aria-expanded="open.has(g.key)"
          :aria-controls="bodyId(g.key)"
          data-testid="step-group-toggle"
          @click="toggle(g.key)"
        >
          <ChevronRight
            :class="[
              'size-4 shrink-0 text-muted-foreground transition-transform',
              open.has(g.key) ? 'rotate-90' : '',
            ]"
            aria-hidden="true"
          />
          <span
            class="min-w-0 flex-1 basis-40 truncate font-medium"
            data-testid="step-group-name"
            >{{ labelOf(g.key) }}</span
          >
          <span
            class="text-sm text-muted-foreground tabular-nums"
            data-testid="step-group-count"
            >{{ plural(g.steps.length, "execution") }}</span
          >
          <span
            v-if="g.failed > 0"
            class="text-sm text-destructive tabular-nums"
            data-testid="step-group-failed"
            >{{ g.failed }} failed</span
          >
          <span
            v-if="g.retried > 0"
            class="text-sm text-muted-foreground tabular-nums"
            data-testid="step-group-retried"
            >{{ g.retried }} retried</span
          >
        </button>
        <ol
          v-if="open.has(g.key)"
          :id="bodyId(g.key)"
          class="divide-y divide-border border-t border-dashed border-border bg-muted/20"
          data-testid="step-group-rows"
        >
          <PipelineStepRow
            v-for="s in g.steps"
            :key="`${s.traceId}:${s.spanId}`"
            :step="s"
            :turn-to="turnTo"
          />
        </ol>
      </li>
    </ul>
    <p
      v-if="stepsTruncated"
      class="mt-2 text-xs text-muted-foreground"
      data-testid="steps-truncated"
    >
      Only the first steps of a long run are shown.
    </p>
  </div>
</template>
