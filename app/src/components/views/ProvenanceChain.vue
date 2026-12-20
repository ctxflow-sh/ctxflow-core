<script setup lang="ts">
/**
 * The chain of one item, as the body of a panel or a sheet: the provenance graph walked backward from
 * the item, with its freshness line and the steps list. The item is named by the turn, the span id of
 * the tool call and the rank, so a link to it survives a replay; or by `start` when it is a record or
 * an artifact version. An environment with no steps says how to get the chain instead of drawing a
 * graph of one node. `title` is emitted with the name of the item as the graph spells it.
 */

import { computed, watch } from "vue";
import { useProvenanceGraph } from "@/composables/useProvenanceGraph";
import ChainFreshnessLine from "@/components/views/ChainFreshnessLine.vue";
import NotInstrumented from "@/components/views/NotInstrumented.vue";
import ProvenanceGraph from "@/components/views/ProvenanceGraph.vue";
import type {
  ProvenanceItemProps,
  ProvenanceStart,
} from "@/composables/useProvenanceGraph";
import { artifactName } from "@/lib/provenance-graph";
import ViewError from "@/components/views/ViewError.vue";
import { Skeleton } from "@/components/ui/skeleton";
import PanelEmpty from "@/components/views/PanelEmpty.vue";

const props = defineProps<ProvenanceItemProps>();
const emit = defineEmits<{ title: [title: string] }>();

const base = computed<ProvenanceStart | null>(() => {
  if (props.start !== undefined) return props.start;
  const { turnRef, call, rank } = props;
  return turnRef === undefined || call === undefined || rank === undefined
    ? null
    : { start: "item", turn: turnRef, call, rank };
});
const chain = useProvenanceGraph(props.environmentId, base, "backward");
/** The item as the graph names it (the same name its start node shows); the given name until the graph arrives. */
const title = computed(() => {
  const graph = chain.graph.value;
  const start = graph?.nodes.find((n) => n.type === "artifact" && n.start);
  return start?.type === "artifact" && graph?.start.match !== "none"
    ? artifactName(start)
    : props.name;
});
watch(title, (t) => emit("title", t), { immediate: true });
const noStep = computed(
  () => chain.graph.value?.nodes.every((n) => n.type !== "step") ?? false,
);
</script>

<template>
  <div class="flex flex-col gap-3" data-testid="provenance-chain">
    <ViewError
      v-if="chain.error.value"
      what="the chain"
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
    <template v-else>
      <NotInstrumented
        v-if="!chain.graph.value.instrumented"
        testid="provenance-not-instrumented"
      />
      <PanelEmpty
        v-if="chain.graph.value.start.match === 'none'"
        class="m-0"
        data-testid="provenance-none"
      >
        This item is not in the provenance graph yet.
      </PanelEmpty>
      <template v-else>
        <ChainFreshnessLine
          v-if="chain.graph.value.chain"
          :freshness="chain.graph.value.chain"
          :nodes="chain.graph.value.nodes"
        />
        <ProvenanceGraph
          :graph="chain.graph.value"
          :turn-to="turnTo"
          :run-to="runTo"
          :chain="chain"
        />
        <p
          v-if="noStep && chain.graph.value.instrumented"
          class="text-sm text-muted-foreground"
          data-testid="provenance-no-step"
        >
          No step produced it in this environment.
        </p>
      </template>
    </template>
  </div>
</template>
