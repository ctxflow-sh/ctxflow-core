<script setup lang="ts">
/**
 * A list and the detail of the selected row. From `lg` they share the height with a draggable
 * separator (pointer, or arrows, PageUp/PageDown, Home and End) and the size is kept in
 * `localStorage`: `vertical` puts the detail above the list, `horizontal` puts it to the right.
 * The detail opens with a 140 ms fade and slide (none under reduced motion). From `md` to `lg`
 * they stack and the page scrolls. Below `md` an open detail takes the whole area behind a "Back"
 * button and the list is hidden. `orientation` is fixed at mount (it sets the axis of the
 * separator). `close` is emitted by that button and by the close button of the header.
 */
import { ChevronLeft, X } from "@lucide/vue";
import { useStorage } from "@vueuse/core";
import { computed, ref } from "vue";
import { usePanelResize } from "@/composables/usePanelResize";

const props = withDefaults(
  defineProps<{
    /** The detail is visible. */
    open: boolean;
    /** `vertical`: detail on top, list below. `horizontal`: detail on the right. */
    orientation?: "vertical" | "horizontal";
    /** Key prefix in `localStorage` for the size. */
    storageKey: string;
    /** Accessible name of the split and of its separator. */
    label: string;
    /** `data-testid` of the close button of the header. */
    closeTestid?: string;
    /** `data-testid` of the "Back" button of the header (below `md`). */
    backTestid?: string;
    /** `data-testid` of the detail section. */
    detailTestid?: string;
    /** First size of a vertical detail as a share of the window height (else 320 px). */
    initialShare?: number;
  }>(),
  {
    orientation: "horizontal",
    closeTestid: "split-close",
    backTestid: "split-back",
    detailTestid: "split-detail",
  },
);
defineEmits<{ close: [] }>();

const vertical = computed(() => props.orientation === "vertical");
/** Size of the detail the first time, and the smallest it can be, in pixels. */
const MIN = 200;
const size = useStorage<number>(
  `${props.storageKey}.size`,
  props.orientation === "vertical"
    ? Math.round(Math.max(320, (props.initialShare ?? 0) * window.innerHeight))
    : 420,
);
const root = ref<HTMLElement | null>(null);
const { shown, ceiling, dragging, handlers } = usePanelResize({
  size,
  axis: props.orientation === "vertical" ? "y" : "x",
  anchor: props.orientation === "vertical" ? "start" : "end",
  min: MIN,
  step: 24,
  reserve: 160,
  reference: () => root.value,
});
</script>

<template>
  <div
    ref="root"
    :class="[
      'flex min-h-0 flex-1 flex-col lg:overflow-hidden',
      !vertical && 'lg:flex-row',
    ]"
    :style="{ '--split-size': `${shown}px` }"
    role="group"
    :aria-label="label"
    data-testid="split-view"
    :data-open="open ? 'true' : 'false'"
  >
    <section
      v-if="open"
      :class="[
        'relative flex min-h-0 min-w-0 flex-col bg-background max-md:flex-1',
        // Opens with a short fade and slide (opacity/transform only). The section mounts when the
        // detail opens, so switching rows while open does not replay it.
        'motion-safe:animate-in motion-safe:fade-in-0 motion-safe:duration-140 motion-safe:ease-out',
        vertical
          ? 'motion-safe:slide-in-from-top-2'
          : 'motion-safe:slide-in-from-right-2',
        vertical
          ? 'order-first border-b border-border lg:h-(--split-size) lg:shrink-0'
          : 'order-last border-t border-border lg:w-(--split-size) lg:shrink-0 lg:border-t-0 lg:border-l',
      ]"
      :aria-label="`${label} detail`"
      :data-testid="detailTestid"
    >
      <header
        class="flex h-8 shrink-0 items-center gap-2 border-b border-border bg-sidebar px-2 text-xs"
      >
        <button
          type="button"
          class="inline-flex h-6 items-center gap-0.5 rounded-md px-1.5 text-muted-foreground outline-none hover:bg-accent hover:text-foreground focus-visible:ring-[3px] focus-visible:ring-ring/50 md:hidden"
          :data-testid="backTestid"
          @click="$emit('close')"
        >
          <ChevronLeft class="size-4" aria-hidden="true" />Back
        </button>
        <div class="flex min-w-0 flex-1 items-center gap-2">
          <slot name="detail-header" />
        </div>
        <button
          type="button"
          class="inline-flex size-6 items-center justify-center rounded-md text-muted-foreground outline-none hover:bg-accent hover:text-foreground focus-visible:ring-[3px] focus-visible:ring-ring/50 max-md:hidden"
          aria-label="Close the detail"
          :data-testid="closeTestid"
          @click="$emit('close')"
        >
          <X class="size-4" aria-hidden="true" />
        </button>
      </header>
      <div class="min-h-0 flex-1 lg:overflow-auto"><slot name="detail" /></div>
      <div
        role="separator"
        :aria-orientation="vertical ? 'horizontal' : 'vertical'"
        :aria-label="`Resize the ${label.toLowerCase()} detail`"
        :aria-valuenow="shown"
        :aria-valuemin="MIN"
        :aria-valuemax="Math.max(MIN, ceiling)"
        tabindex="0"
        :class="[
          'group absolute z-10 hidden touch-none outline-none lg:block',
          vertical
            ? 'inset-x-0 -bottom-1.5 h-3 cursor-row-resize'
            : 'inset-y-0 -left-1.5 w-3 cursor-col-resize',
        ]"
        data-testid="split-resize"
        v-on="handlers"
      >
        <span
          :class="[
            'absolute rounded-full bg-border transition-colors duration-(--fc-hover) group-hover:bg-primary/60 group-focus-visible:bg-primary',
            vertical
              ? 'inset-x-0 mx-auto top-1 h-1 w-12'
              : 'inset-y-0 my-auto left-1 h-12 w-1',
            dragging && 'bg-primary',
          ]"
        />
      </div>
    </section>
    <section
      :class="[
        'min-h-0 min-w-0 flex-1 lg:overflow-auto',
        open && 'max-md:hidden',
      ]"
      :aria-label="`${label} list`"
      data-testid="split-list"
    >
      <slot name="list" />
    </section>
  </div>
</template>
