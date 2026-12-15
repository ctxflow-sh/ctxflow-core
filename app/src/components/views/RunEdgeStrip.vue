<script setup lang="ts">
/** The items of an opened data edge, as chips inside the graph: each one can be picked, the rest is one "more" chip. */
import { X } from "@lucide/vue";
import type { RunItem } from "#shared/pipelines";
import { Skeleton } from "@/components/ui/skeleton";
import type { PickedItem } from "@/composables/useRunPageState";
import { itemsLabel, type RunStripNode } from "@/lib/run-graph";

const props = defineProps<{
  node: RunStripNode;
  /** The items of the edge; null while they load. */
  chips: RunItem[] | null;
  picked: PickedItem | null;
}>();
defineEmits<{ close: []; more: []; pick: [item: RunItem] }>();

const isPicked = (i: RunItem): boolean =>
  props.picked !== null &&
  props.picked.ref === i.ref &&
  props.picked.kind === i.kind;
</script>

<template>
  <div class="flex w-full min-w-0 flex-col gap-1.5">
    <div class="flex items-center justify-between gap-2">
      <span class="truncate text-xs text-muted-foreground">{{
        itemsLabel(node.edge.items)
      }}</span>
      <button
        type="button"
        class="inline-flex size-5 items-center justify-center rounded text-muted-foreground outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring/60"
        aria-label="Close the items"
        data-testid="edge-close"
        @click="$emit('close')"
      >
        <X class="size-3.5" aria-hidden="true" />
      </button>
    </div>
    <ul class="rv-in grid grid-cols-2 gap-1.5" data-testid="edge-chips">
      <template v-if="chips === null">
        <li v-for="k in node.shown" :key="k">
          <Skeleton class="h-6 w-full" />
        </li>
      </template>
      <template v-else>
        <li
          v-for="i in chips.slice(0, node.shown)"
          :key="`${i.kind}:${i.ref}:${i.versionKey}`"
          class="min-w-0"
        >
          <button
            type="button"
            :class="[
              'block h-6 w-full truncate rounded-md border px-2 text-left text-xs outline-none transition-colors duration-(--fc-hover) focus-visible:ring-2 focus-visible:ring-ring/60',
              isPicked(i)
                ? 'border-primary bg-primary/15 text-foreground'
                : 'border-border bg-card text-muted-foreground hover:border-primary/60 hover:text-foreground',
            ]"
            :title="`${i.kind}: ${i.name}`"
            :aria-pressed="isPicked(i)"
            data-testid="edge-chip"
            :data-kind="i.kind"
            :data-ref="i.ref"
            @click="$emit('pick', i)"
          >
            {{ i.name }}
          </button>
        </li>
      </template>
      <li v-if="node.more > 0">
        <button
          type="button"
          class="block h-6 w-full truncate rounded-md border border-dashed border-primary/60 px-2 text-left text-xs text-primary outline-none hover:bg-primary/10 focus-visible:ring-2 focus-visible:ring-ring/60"
          data-testid="edge-more"
          @click="$emit('more')"
        >
          +{{ node.more }} more
        </button>
      </li>
    </ul>
  </div>
</template>
