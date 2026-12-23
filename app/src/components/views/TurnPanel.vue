<script setup lang="ts">
/**
 * What the multifunction panel under a turn shows for the selected tab: the timeline of the turn's
 * spans, the lineage (provenance chain) of the selected item, the detail of the selected span, or the scores
 * of the turn with the annotation form beside them.
 * The spans come from the turn's trace and are read only for the tabs that need them.
 */
import { useQuery } from "@tanstack/vue-query";
import { computed, nextTick, ref } from "vue";
import type { AnalyticsTurnDetailBody as TurnDetail } from "@/generated/api/types.gen";
import type { MissingSignal } from "@/components/views/UnavailableBanner.vue";
import LineageGraph from "@/components/views/LineageGraph.vue";
import ProvenanceChain from "@/components/views/ProvenanceChain.vue";
import TurnGantt from "@/components/views/TurnGantt.vue";
import TurnSpanDetail from "@/components/views/TurnSpanDetail.vue";
import ViewError from "@/components/views/ViewError.vue";
import { Skeleton } from "@/components/ui/skeleton";
import SendToQueue from "@/components/queues/SendToQueue.vue";
import AnnotationForm from "@/components/scores/AnnotationForm.vue";
import TraceScores from "@/components/scores/TraceScores.vue";
import { useOrgRole } from "@/composables/useOrgRole";
import { usePageEscape } from "@/composables/usePageEscape";
import { useEnvPathOf } from "@/composables/useEnvPathOf";
import type { PickedItem, TurnPanelName } from "@/composables/useTurnSelection";
import { turnSpans } from "@/lib/turn-gantt";
import { callSpanRef, type CallRow } from "@/lib/turn-view";
import { getTraceOptions } from "@/generated/api/@tanstack/vue-query.gen";

const props = defineProps<{
  projectId: string;
  environmentId: string;
  turn: TurnDetail;
  /** The calls of the turn (see `callRows`): the lineage graph is drawn from them. */
  calls: CallRow[];
  /** Signals the retrieval of the turn needs and the environment does not measure. */
  missing: { retrieval: MissingSignal[] };
  panel: TurnPanelName;
  /** The item of the lineage panel and its visible name. */
  item: PickedItem | null;
  itemName: string;
  /** Ref of the selected span; the turn's root span when null. */
  span: string | null;
}>();
const emit = defineEmits<{
  pickSpan: [spanRef: string];
  pickItem: [item: PickedItem];
  clearItem: [];
}>();

const pathOf = useEnvPathOf();
const { can } = useOrgRole();
const canAnnotate = computed(() => can({ score: ["annotate"] }));
const needsSpans = computed(
  () => props.panel === "timeline" || props.panel === "detail",
);
const trace = useQuery(
  computed(() => ({
    ...getTraceOptions({
      path: {
        environmentId: props.environmentId,
        traceRef: props.turn.span.traceRef,
      },
    }),
    enabled: needsSpans.value,
  })),
);
/** The turn's own spans: its trace may hold other turns. */
const spans = computed(() => {
  const all = trace.data.value?.spans ?? [];
  const root = all.find((s) => s.spanRef === props.turn.span.spanRef);
  return turnSpans(all, root?.spanId ?? "");
});
const selected = computed(
  () => spans.value.find((s) => s.spanRef === props.span) ?? spans.value[0],
);

/** Heading of the lineage tab: the item as the graph names it, reported by the chain. */
const title = ref<string | null>(null);
/** The `item_ref` of the picked item, the key of its node in the graph. */
const selectedRef = computed(() => {
  const picked = props.item;
  if (picked === null) return null;
  return (
    props.calls
      .filter((c) => callSpanRef(c) === picked.call)
      .flatMap((c) => c.chunks)
      .find((x) => x.item.rank === picked.rank)?.item.ref ?? null
  );
});
/** A node of the graph is picked: the first call that delivered the chunk names the item. */
function pickRef(ref: string): void {
  for (const c of props.calls) {
    const call = callSpanRef(c);
    const row = c.chunks.find((x) => x.item.ref === ref);
    if (call !== null && row !== undefined) {
      emit("pickItem", { call, rank: row.item.rank });
      return;
    }
  }
}
/** The graph, to give the focus back to the node that was picked. */
const graphRef = ref<{ focusItem: (ref: string) => Promise<void> } | null>(
  null,
);
/** Lets go of the picked item and puts the focus back on its node, else on the graph. */
async function clear(): Promise<void> {
  const picked = selectedRef.value;
  emit("clearItem");
  await nextTick();
  if (picked !== null) await graphRef.value?.focusItem(picked);
}
/** Esc lets go of the picked item while the Lineage tab shows one. */
usePageEscape(() => {
  if (props.panel === "lineage" && props.item !== null) void clear();
});
const turnTo = (ref: string): string => pathOf(`turns/${ref}`);
const runTo = (ref: string): string => pathOf(`pipelines/${ref}`);
</script>

<template>
  <div>
    <div v-if="panel === 'lineage'" class="pt-2.5" data-testid="panel-lineage">
      <LineageGraph
        ref="graphRef"
        :turn="turn"
        :calls="calls"
        list-href="#context-list"
        :selected="selectedRef"
        :missing-retrieval="missing.retrieval"
        @pick="pickRef"
        @clear="clear"
      />
      <div
        v-if="item !== null"
        class="mt-1 flex flex-col gap-2 border-t border-border px-3.5 pt-2.5"
        data-testid="panel-lineage-item"
      >
        <div class="flex items-center justify-between gap-2">
          <p class="text-sm" data-testid="panel-lineage-title">
            Chain of <span class="font-medium">{{ title ?? itemName }}</span>
          </p>
          <button
            type="button"
            class="inline-flex min-h-6 items-center rounded-md px-2 text-sm text-primary outline-none hover:bg-accent focus-visible:ring-3 focus-visible:ring-ring/50"
            data-testid="panel-lineage-clear"
            @click="clear"
          >
            Show whole turn
          </button>
        </div>
        <ProvenanceChain
          :key="`${item.call}:${item.rank}`"
          :environment-id="environmentId"
          :turn-ref="turn.ref"
          :call="item.call"
          :rank="item.rank"
          :name="itemName"
          :turn-to="turnTo"
          :run-to="runTo"
          @title="(t) => (title = t)"
        />
      </div>
    </div>
    <div
      v-else-if="panel === 'scores'"
      :class="[
        'grid min-w-0 gap-x-6 gap-y-4',
        canAnnotate && 'lg:grid-cols-[minmax(0,1fr)_18rem]',
      ]"
      data-testid="panel-scores"
    >
      <div class="flex min-w-0 flex-col">
        <div v-if="canAnnotate" class="flex justify-end pt-2">
          <SendToQueue
            :key="turn.traceId"
            :project-id="projectId"
            :environment-id="environmentId"
            :selection="() => ({ traceIds: [turn.traceId] })"
            what="this turn"
          />
        </div>
        <TraceScores
          :key="turn.traceId"
          :project-id="projectId"
          :environment-id="environmentId"
          :trace-id="turn.traceId"
          :trace-ref="turn.span.traceRef"
        />
      </div>
      <aside
        v-if="canAnnotate"
        class="border-t border-border pt-3 lg:border-t-0 lg:border-l lg:pl-4"
      >
        <AnnotationForm
          :key="turn.traceId"
          :project-id="projectId"
          :environment-id="environmentId"
          :trace-id="turn.traceId"
        />
      </aside>
    </div>
    <template v-else>
      <ViewError
        v-if="trace.isError.value"
        class="m-3.5"
        what="the spans of the turn"
        @retry="void trace.refetch()"
      />
      <div v-else-if="trace.isPending.value" class="flex flex-col gap-2 p-3.5">
        <Skeleton class="h-5 w-1/3" />
        <Skeleton class="h-24 w-full" />
      </div>
      <p
        v-else-if="spans.length === 0"
        class="px-3.5 py-3 text-sm text-muted-foreground"
        data-testid="panel-no-spans"
      >
        No spans of this turn were received.
      </p>
      <div v-else-if="panel === 'timeline'" data-testid="panel-timeline">
        <TurnGantt
          :spans="spans"
          :selected="selected?.spanRef ?? null"
          @select="(ref) => $emit('pickSpan', ref)"
        />
      </div>
      <div v-else-if="selected !== undefined" data-testid="panel-detail">
        <TurnSpanDetail :span="selected" :spans="spans" />
      </div>
    </template>
  </div>
</template>
