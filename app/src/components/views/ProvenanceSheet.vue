<script setup lang="ts">
/**
 * The chain of one item a turn received: a right sheet with the provenance graph walked
 * backward from the item. The turn stays behind it. The item is named by the turn, the span id of the
 * tool call and the rank, so a link to it survives a replay.
 */

import { computed } from "vue";
import { useProvenanceGraph } from "@/composables/useProvenanceGraph";
import ChainWalkBody, {
  chainTitle,
} from "@/components/views/ChainWalkBody.vue";
import type { ProvenanceStart } from "@/composables/useProvenanceGraph";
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
const title = computed(() => chainTitle(chain, props.name));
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
      <div class="px-4 pb-6">
        <ChainWalkBody :chain="chain" :turn-to="turnTo" :run-to="runTo" />
      </div>
    </SheetContent>
  </Sheet>
</template>
