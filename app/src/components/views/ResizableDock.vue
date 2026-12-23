<script setup lang="ts">
/**
 * A panel docked under a main block: drag its top edge to resize (or use the arrow keys, Home and End on
 * the handle), collapse it to its header. The height and the collapsed state are kept in `localStorage`.
 * It follows the pointer without any transition; from `lg` up only (below, the panel stacks under the
 * block at its natural height).
 */
import { ChevronDown, ChevronUp } from "@lucide/vue";
import { useStorage } from "@vueuse/core";
import { computed, ref } from "vue";
import { usePanelResize } from "@/composables/usePanelResize";

const props = defineProps<{
  /** Key prefix in `localStorage`. */
  storageKey: string;
  label: string;
  /** The content needs room (a form): it opens taller and keeps a height of its own. */
  tall?: boolean;
}>();

/** Height of the open panel the first time, and the smallest it can be, in pixels. */
const INITIAL = 224;
const MIN = 140;
/** Room the main block keeps above the panel, in pixels; the panel cannot take it. */
const RESERVE = 220;
const TALL = 440;

const normal = useStorage<number>(`${props.storageKey}.height`, INITIAL);
const tallHeight = useStorage<number>(`${props.storageKey}.tall-height`, TALL);
const height = computed({
  get: () => (props.tall ? tallHeight.value : normal.value),
  set: (v: number) => {
    if (props.tall) tallHeight.value = v;
    else normal.value = v;
  },
});
const collapsed = useStorage<boolean>(`${props.storageKey}.collapsed`, false);
const root = ref<HTMLElement | null>(null);
// The dock hangs from the bottom of its section; its parent bounds it.
const { shown, ceiling, dragging, handlers } = usePanelResize({
  size: height,
  axis: "y",
  anchor: "end",
  min: MIN,
  step: 24,
  reserve: RESERVE,
  reference: () => root.value,
  bound: () => root.value?.parentElement ?? null,
  onEnter: () => (collapsed.value = !collapsed.value),
});
defineExpose({ expand: () => (collapsed.value = false), root });
</script>

<template>
  <section
    ref="root"
    :class="[
      'relative flex shrink-0 flex-col border-t border-border bg-background',
      collapsed ? '' : 'lg:h-(--dock-h)',
    ]"
    :style="{ '--dock-h': `${shown}px` }"
    :aria-label="label"
    data-testid="run-panel"
    :data-collapsed="collapsed ? 'true' : 'false'"
  >
    <div
      v-if="!collapsed"
      role="separator"
      aria-orientation="horizontal"
      :aria-label="`Resize the ${label.toLowerCase()}`"
      :aria-valuenow="shown"
      :aria-valuemin="MIN"
      :aria-valuemax="Math.max(MIN, ceiling)"
      tabindex="0"
      class="group absolute inset-x-0 -top-1.5 z-10 hidden h-3 cursor-row-resize touch-none outline-none lg:block"
      data-testid="run-panel-resize"
      v-on="handlers"
    >
      <span
        :class="[
          'mx-auto mt-1 block h-1 w-12 rounded-full bg-border transition-colors duration-(--fc-hover) group-hover:bg-primary/60 group-focus-visible:bg-primary',
          dragging ? 'bg-primary' : '',
        ]"
      />
    </div>
    <slot name="top" />
    <div class="flex min-h-11 shrink-0 items-center gap-2 px-3 sm:px-4">
      <div class="min-w-0 flex-1 overflow-x-auto py-1">
        <slot name="header" />
      </div>
      <button
        type="button"
        class="inline-flex size-8 shrink-0 items-center justify-center rounded-md text-muted-foreground outline-none transition-colors duration-(--fc-hover) hover:bg-accent hover:text-foreground focus-visible:ring-3 focus-visible:ring-ring/50"
        :aria-label="collapsed ? 'Expand the panel' : 'Collapse the panel'"
        :aria-expanded="!collapsed"
        data-testid="run-panel-toggle"
        @click="collapsed = !collapsed"
      >
        <component :is="collapsed ? ChevronUp : ChevronDown" class="size-4" />
      </button>
    </div>
    <div
      v-show="!collapsed"
      class="rv-fade min-h-0 flex-1 overflow-auto px-3 pb-3 sm:px-4"
      data-testid="run-panel-body"
    >
      <slot />
    </div>
  </section>
</template>
