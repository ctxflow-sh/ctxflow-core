<script setup lang="ts">
/**
 * The chain of one item a turn received: a right sheet with the provenance graph walked
 * backward from the item. The turn stays behind it. The item is named by the turn, the span id of the
 * tool call and the rank, so a link to it survives a replay. An environment with no steps says how to
 * get the chain instead of drawing a graph of one node.
 */

import { computed } from "vue";
import { useProvenanceGraph } from "@/composables/useProvenanceGraph";
import ChainFreshnessLine from "@/components/views/ChainFreshnessLine.vue";
import NotInstrumented from "@/components/views/NotInstrumented.vue";
import ProvenanceGraph from "@/components/views/ProvenanceGraph.vue";
import type { ProvenanceStart } from "@/composables/useProvenanceGraph";
import { artifactName } from "@/lib/provenance-graph";
import ViewError from "@/components/views/ViewError.vue";
import { Skeleton } from "@/components/ui/skeleton";
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetHeader,
  SheetTitle,
} from "@/components/ui/sheet";

const props = defineProps<{
  environmentId: string;
  /** The item a turn received: its turn, the `span_ref` of the tool call that delivered it and its rank in it. */
  turnRef?: string;
  call?: string;
  rank?: number;
  /** Start of the walk when it is not an item of a turn (a record or an artifact version a step or a record page names). Wins over the item. */
  start?: ProvenanceStart;
  /** Visible name of the item. */
  name: string;
  turnTo: (turnRef: string) => string;
  runTo: (runRef: string) => string;
}>();
const open = defineModel<boolean>("open", { required: true });

const base = computed<ProvenanceStart | null>(() => {
  if (!open.value) return null;
  if (props.start !== undefined) return props.start;
  const { turnRef, call, rank } = props;
  return turnRef === undefined || call === undefined || rank === undefined
    ? null
    : { start: "item", turn: turnRef, call, rank };
});
const chain = useProvenanceGraph(props.environmentId, base, "backward");
/** The item as the graph names it (the same name its start node shows); the turn's name until the graph arrives. */
const title = computed(() => {
  const graph = chain.graph.value;
  const start = graph?.nodes.find((n) => n.type === "artifact" && n.start);
  return start?.type === "artifact" && graph?.start.match !== "none"
    ? artifactName(start)
    : props.name;
});
const noStep = computed(
  () => chain.graph.value?.nodes.every((n) => n.type !== "step") ?? false,
);
</script>

<template>
  <Sheet v-model:open="open">
    <SheetContent
      side="right"
      class="w-full gap-0 overflow-y-auto sm:max-w-4xl"
      data-testid="provenance-sheet"
    >
      <SheetHeader>
        <SheetTitle>Chain of {{ title }}</SheetTitle>
        <SheetDescription>
          Where this item came from, step by step, as the pipeline reported it.
        </SheetDescription>
      </SheetHeader>
      <div class="flex flex-col gap-3 px-4 pb-6">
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
    </SheetContent>
  </Sheet>
</template>
