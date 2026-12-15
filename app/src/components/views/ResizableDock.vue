<script setup lang="ts">
/**
 * A panel docked under a main block: drag its top edge to resize (or use the arrow keys, Home and End on
 * the handle), collapse it to its header. The height and the collapsed state are kept in `localStorage`.
 * It follows the pointer without any transition; from `lg` up only (below, the panel stacks under the
 * block at its natural height).
 */
import { ChevronDown, ChevronUp } from "@lucide/vue";
import { useEventListener, useStorage } from "@vueuse/core";
import { computed, onMounted, ref } from "vue";

const props = withDefaults(
  defineProps<{
    /** Key prefix in `localStorage`. */
    storageKey: string;
    /** Height of the open panel the first time, in pixels. */
    initial?: number;
    /** Smallest height of the open panel, in pixels. */
    min?: number;
    /** Room the main block keeps above the panel, in pixels; the panel cannot take it. */
    reserve?: number;
    label: string;
  }>(),
  { initial: 250, min: 140, reserve: 220 },
);

const height = useStorage<number>(`${props.storageKey}.height`, props.initial);
const collapsed = useStorage<boolean>(`${props.storageKey}.collapsed`, false);
const root = ref<HTMLElement | null>(null);
const dragging = ref(false);
/** Tallest the panel can be: what the parent has, less the room kept for the main block. */
const ceiling = ref(900);
onMounted(measure);
const STEP = 24;
const clamp = (n: number): number =>
  Math.round(
    Math.min(Math.max(n, props.min), Math.max(props.min, ceiling.value)),
  );
const shown = computed(() => clamp(height.value));

function measure(): void {
  // A wrapper with `display: contents` has no box: the first ancestor with one is the parent.
  let parent = root.value?.parentElement ?? null;
  while (parent !== null && parent.clientHeight === 0) {
    parent = parent.parentElement;
  }
  if (parent) ceiling.value = parent.clientHeight - props.reserve;
}
useEventListener(window, "resize", measure);

function start(e: PointerEvent): void {
  if (collapsed.value) return;
  measure();
  dragging.value = true;
  if (e.currentTarget instanceof HTMLElement)
    e.currentTarget.setPointerCapture(e.pointerId);
}
function move(e: PointerEvent): void {
  if (!dragging.value || root.value === null) return;
  height.value = clamp(root.value.getBoundingClientRect().bottom - e.clientY);
}
function end(): void {
  dragging.value = false;
}
function key(e: KeyboardEvent): void {
  const delta: Record<string, number> = {
    ArrowUp: STEP,
    ArrowDown: -STEP,
    PageUp: 4 * STEP,
    PageDown: -4 * STEP,
  };
  measure();
  if (e.key in delta) height.value = clamp(shown.value + (delta[e.key] ?? 0));
  else if (e.key === "Home") height.value = clamp(ceiling.value);
  else if (e.key === "End") height.value = props.min;
  else if (e.key === "Enter") collapsed.value = !collapsed.value;
  else return;
  e.preventDefault();
}
defineExpose({ expand: () => (collapsed.value = false) });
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
      :aria-valuemin="min"
      :aria-valuemax="Math.max(min, ceiling)"
      tabindex="0"
      :class="[
        'group absolute inset-x-0 -top-1.5 z-10 hidden h-3 cursor-row-resize touch-none outline-none lg:block',
      ]"
      data-testid="run-panel-resize"
      @pointerdown="start"
      @pointermove="move"
      @pointerup="end"
      @pointercancel="end"
      @keydown="key"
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
      <div class="min-w-0 flex-1 overflow-x-auto">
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
