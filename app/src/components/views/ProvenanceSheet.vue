<script setup lang="ts">
/**
 * The chain of one item a turn received: a right sheet with the provenance graph walked
 * backward from the item (see {@link ProvenanceChain}). The turn stays behind it.
 */

import { ref } from "vue";
import ProvenanceChain from "@/components/views/ProvenanceChain.vue";
import type { ProvenanceItemProps } from "@/composables/useProvenanceGraph";
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetHeader,
  SheetTitle,
} from "@/components/ui/sheet";

const props = defineProps<ProvenanceItemProps>();
const open = defineModel<boolean>("open", { required: true });
const title = ref(props.name);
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
      <ProvenanceChain
        v-if="open"
        class="px-4 pb-6"
        :environment-id="environmentId"
        :turn-ref="turnRef"
        :call="call"
        :rank="rank"
        :start="start"
        :name="name"
        :turn-to="turnTo"
        :run-to="runTo"
        @title="(t) => (title = t)"
      />
    </SheetContent>
  </Sheet>
</template>
