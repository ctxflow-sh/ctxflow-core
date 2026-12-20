<script setup lang="ts">
/**
 * The items of an opened data edge, as a panel hanging from the edge on the graph (at screen scale, so
 * the text is readable at any zoom): each one can be picked, the rest is one "more" button.
 */
import { X } from "@lucide/vue";
import { computed } from "vue";
import { Skeleton } from "@/components/ui/skeleton";
import { isSamePick, type PickedItem } from "@/composables/useRunPageState";
import {
  edgeItemCount,
  EXPAND_MAX,
  itemsLabel,
  middleEllipsis,
} from "@/lib/run-graph";
import type {
  AnalyticsRunGraphEdge as RunGraphEdge,
  AnalyticsRunItem as RunItem,
} from "@/generated/api/types.gen";

const props = defineProps<{
  edge: RunGraphEdge;
  /** The items of the edge; null while they load. */
  chips: RunItem[] | null;
  picked: PickedItem | null;
}>();
defineEmits<{ close: []; more: []; pick: [item: RunItem] }>();

/** Longest text of a chip before its middle is cut. */
const CHIP_CHARS = 34;
/** The name of an item without its kind (the header of the panel says it): `chunk 0362…` is `0362…`. */
function chipText(i: RunItem): string {
  const bare = i.name.startsWith(`${i.kind} `)
    ? i.name.slice(i.kind.length + 1)
    : i.name;
  return middleEllipsis(bare, CHIP_CHARS, 0.35);
}
/** Chips shown and items left to the list: they follow the edge, since the panel is reused when another edge opens. */
const shown = computed(() => Math.min(EXPAND_MAX, edgeItemCount(props.edge)));
const more = computed(() =>
  Math.max(0, edgeItemCount(props.edge) - shown.value),
);
</script>

<template>
  <div
    class="flex min-h-0 w-72 flex-col rounded-lg border border-primary/60 bg-popover p-2 text-popover-foreground shadow-lg"
    role="group"
    :aria-label="`Items from ${edge.from} to ${edge.to}`"
    data-testid="edge-items"
    :data-edge-id="edge.id"
    @keydown.esc.stop="$emit('close')"
  >
    <div class="mb-1.5 flex items-center justify-between gap-2">
      <span class="truncate text-xs font-medium">{{
        itemsLabel(edge.items)
      }}</span>
      <button
        type="button"
        class="inline-flex size-6 items-center justify-center rounded text-muted-foreground outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring/60"
        aria-label="Close the items"
        data-testid="edge-close"
        @click="$emit('close')"
      >
        <X class="size-4" aria-hidden="true" />
      </button>
    </div>
    <ul
      class="flex min-h-0 flex-col gap-1 overflow-y-auto"
      data-testid="edge-chips"
    >
      <template v-if="chips === null">
        <li v-for="k in shown" :key="k"><Skeleton class="h-7 w-full" /></li>
      </template>
      <template v-else>
        <li
          v-for="i in chips.slice(0, shown)"
          :key="`${i.kind}:${i.ref}:${i.versionKey}`"
        >
          <button
            type="button"
            :class="[
              'block h-7 w-full rounded-md border px-2 text-left text-xs outline-none transition-colors duration-(--fc-hover) focus-visible:ring-2 focus-visible:ring-ring/60',
              isSamePick(picked, i)
                ? 'border-primary bg-primary/15 text-foreground'
                : 'border-border bg-card text-muted-foreground hover:border-primary/60 hover:text-foreground',
            ]"
            :title="`${i.kind}: ${i.name}`"
            :aria-pressed="isSamePick(picked, i)"
            data-testid="edge-chip"
            :data-kind="i.kind"
            :data-ref="i.ref"
            @click="$emit('pick', i)"
          >
            <span class="block truncate">{{ chipText(i) }}</span>
          </button>
        </li>
      </template>
      <li v-if="more > 0">
        <button
          type="button"
          class="block h-7 w-full rounded-md border border-dashed border-primary/60 px-2 text-left text-xs text-primary outline-none hover:bg-primary/10 focus-visible:ring-2 focus-visible:ring-ring/60"
          data-testid="edge-more"
          @click="$emit('more')"
        >
          +{{ more }} more in the list
        </button>
      </li>
    </ul>
  </div>
</template>
