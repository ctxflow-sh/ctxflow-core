<script lang="ts">
import type { useProvenanceGraph } from "@/composables/useProvenanceGraph";
import { artifactName } from "@/lib/provenance-graph";
import { computed } from "vue";
import ChainFreshnessLine from "@/components/views/ChainFreshnessLine.vue";
import NotInstrumented from "@/components/views/NotInstrumented.vue";
import ProvenanceGraph from "@/components/views/ProvenanceGraph.vue";
import ViewError from "@/components/views/ViewError.vue";
import { Skeleton } from "@/components/ui/skeleton";

/** The walk a {@link ChainWalkBody} shows: what `useProvenanceGraph` returns. */
export type ProvenanceWalk = ReturnType<typeof useProvenanceGraph>;

/** The item as the graph names it (the same name its start node shows); `fallback` until the graph arrives. */
export function chainTitle(chain: ProvenanceWalk, fallback: string): string {
  const graph = chain.graph.value;
  const start = graph?.nodes.find((n) => n.type === "artifact" && n.start);
  return start?.type === "artifact" && graph?.start.match !== "none"
    ? artifactName(start)
    : fallback;
}
</script>

<script setup lang="ts">
/**
 * The body of the chain of one item (temporary twin of `ProvenanceChain` from the record-detail task: after the merge the lineage panel switches to it and this file goes): the provenance graph walked backward from it, with its states
 * (loading, error, not instrumented, not in the graph). The sheet of a record page and the lineage
 * panel of a turn both show it. An environment with no steps says how to get the chain instead of
 * drawing a graph of one node.
 */

const props = defineProps<{
  chain: ProvenanceWalk;
  turnTo: (turnRef: string) => string;
  runTo: (runRef: string) => string;
}>();
const noStep = computed(
  () => props.chain.graph.value?.nodes.every((n) => n.type !== "step") ?? false,
);
</script>

<template>
  <div class="flex flex-col gap-3">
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
      <p
        v-if="chain.graph.value.start.match === 'none'"
        class="rounded-lg border border-dashed border-border p-6 text-sm text-muted-foreground"
        data-testid="provenance-none"
      >
        This item is not in the provenance graph yet.
      </p>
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
