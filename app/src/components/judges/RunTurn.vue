<script setup lang="ts">
/**
 * One turn of a run: its state, why it was skipped or failed, and for a scored one the score the judge gives it now
 * with its reason. The question and the turn link come from the score list of the page when it holds the turn.
 */
import { useQuery } from "@tanstack/vue-query";
import { computed } from "vue";
import { RouterLink } from "vue-router";
import { useEnvPathOf } from "@/composables/useEnvPathOf";
import { reasonText } from "@/lib/judges";
import { scoreValueText } from "@/lib/scores";
import { traceRefOf } from "@/lib/trace-ref";
import { traceTo } from "@/lib/trace-links";
import { listScoresOptions } from "@/generated/api/@tanstack/vue-query.gen";
import type {
  EvalsListedScoreBody,
  EvalsRunItemBody,
} from "@/generated/api/types.gen";

const props = defineProps<{
  projectId: string;
  environmentId: string;
  item: EvalsRunItemBody;
  /** Field and judge of the run; null while unknown. */
  fieldId: string | null;
  evaluatorId: string;
  /** The judge's score of this trace from the page's list, `null` when the list does not hold it. */
  listed: EvalsListedScoreBody | null;
  /** True once the list of the page answered: only then is a turn read on its own. */
  settled: boolean;
}>();

const pathOf = useEnvPathOf();

const own = useQuery(
  computed(() => ({
    ...listScoresOptions({
      path: {
        projectId: props.projectId,
        environmentId: props.environmentId,
      },
      query: {
        traceId: props.item.traceId,
        fieldId: props.fieldId ?? "",
        source: "judge",
        author: props.evaluatorId,
        limit: 1,
      },
    }),
    enabled:
      props.item.status === "scored" &&
      props.settled &&
      props.listed === null &&
      props.fieldId !== null,
  })),
);
const score = computed(() =>
  props.item.status === "scored"
    ? (props.listed ?? own.data.value?.items[0] ?? null)
    : null,
);

const traceRef = useQuery(
  computed(() => ({
    queryKey: ["trace-ref", props.environmentId, props.item.traceId],
    queryFn: () => traceRefOf(props.environmentId, props.item.traceId),
    staleTime: Infinity,
  })),
);
const to = computed(() => {
  const turn = score.value?.turnRef;
  if (turn !== undefined)
    return {
      path: pathOf(`turns/${encodeURIComponent(turn)}`),
      query: { panel: "scores" },
    };
  const ref = traceRef.data.value;
  return ref === undefined ? null : traceTo(pathOf, ref);
});
const question = computed(() => score.value?.question);

const STATUS_LABELS: Record<EvalsRunItemBody["status"], string> = {
  pending: "Waiting",
  running: "Being judged",
  scored: "Scored",
  skipped: "Skipped",
  failed: "Failed",
};
</script>

<template>
  <li
    class="flex flex-col gap-1 px-4 py-2.5 text-sm"
    data-testid="judge-run-turn"
    :data-status="item.status"
    :data-trace="item.traceId"
  >
    <div class="flex flex-wrap items-baseline justify-between gap-x-4">
      <RouterLink
        v-if="to !== null"
        :to="to"
        class="line-clamp-2 min-w-0 rounded-sm [overflow-wrap:anywhere] text-primary underline-offset-4 outline-none hover:underline focus-visible:ring-[3px] focus-visible:ring-ring/50"
        :class="question === undefined && 'font-mono text-[13px]'"
        data-testid="judge-run-turn-link"
        >{{ question ?? `Trace ${item.traceId.slice(0, 12)}` }}</RouterLink
      >
      <span class="shrink-0 text-muted-foreground">
        <span :class="item.status === 'failed' && 'text-destructive'">{{
          STATUS_LABELS[item.status]
        }}</span>
        <strong
          v-if="score !== null"
          class="ml-2 font-semibold text-foreground tabular-nums"
          data-testid="judge-run-turn-value"
          >{{ scoreValueText(score) }}</strong
        >
      </span>
    </div>
    <p
      v-if="item.reason !== null"
      class="text-[13px] text-muted-foreground"
      data-testid="judge-run-turn-reason"
    >
      {{ reasonText(item.reason)
      }}{{ item.status === "pending" ? ". It will be tried again." : "" }}
    </p>
    <p
      v-if="score !== null && score.comment !== null"
      class="text-[13px] [overflow-wrap:anywhere] whitespace-pre-wrap"
      data-testid="judge-run-turn-comment"
    >
      {{ score.comment }}
    </p>
  </li>
</template>
