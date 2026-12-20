<script setup lang="ts">
/**
 * The density of the whole kept chain, one bar per bucket, with the brush that is the window of the
 * lanes: drag it to pan, drag a handle to resize that end, press the track to centre it there; the
 * arrows move it by a quarter of its span. Without data it shows pulsing placeholder bars.
 */
import { dayMonthOf, hourMinuteOf } from "#shared/format-time";
import { computed, ref } from "vue";
import {
  barHeight,
  centreWindow,
  overviewTicks,
  panWindow,
  resizeWindow,
  type TimeWindow,
} from "@/lib/ledger-timeline";
import type { LedgerTimelineBucketBody } from "@/generated/api/types.gen";

const props = defineProps<{
  /** The kept chain: what the bars cover. */
  range: TimeWindow;
  /** Null while the buckets are read. */
  buckets: LedgerTimelineBucketBody[] | null;
  window: TimeWindow;
  skeleton: boolean;
  /** When the event the last verification failed at was received: drawn as a red line. */
  brokenTime: number | null;
}>();
const emit = defineEmits<{ "update:window": [TimeWindow] }>();

const SKELETON_BARS = 90;
const BRUSH_MIN_PX = 8;

const total = computed(
  () => props.buckets?.reduce((sum, b) => sum + b.events, 0) ?? 0,
);
const max = computed(() =>
  Math.max(0, ...(props.buckets ?? []).map((b) => b.events)),
);
const span = computed(() => props.range.to - props.range.from);
const left = computed(
  () => ((props.window.from - props.range.from) / span.value) * 100,
);
const width = computed(
  () => ((props.window.to - props.window.from) / span.value) * 100,
);
/** Where the break line stands, in percent of the range; null when it is unknown or outside. */
const breakAt = computed(() => {
  const t = props.brokenTime;
  if (t === null || t < props.range.from || t > props.range.to) return null;
  return ((t - props.range.from) / span.value) * 100;
});
const ticks = computed(() => overviewTicks(props.range));
const valueText = computed(() => {
  const stamp = (t: number): string =>
    `${dayMonthOf(new Date(t))}, ${hourMinuteOf(new Date(t))}`;
  return `${stamp(props.window.from)} to ${stamp(props.window.to)}`;
});

const track = ref<HTMLElement | null>(null);
type Mode = "pan" | "from" | "to";
let drag: { mode: Mode; startX: number; start: TimeWindow } | null = null;

/** The time under a pointer at `clientX`. */
function timeAt(clientX: number): number {
  const box = track.value?.getBoundingClientRect();
  if (box === undefined || box.width === 0) return props.range.from;
  return props.range.from + ((clientX - box.left) / box.width) * span.value;
}

function onDown(event: PointerEvent): void {
  const target = event.target;
  const handle =
    target instanceof HTMLElement ? target.dataset.handle : undefined;
  const inside =
    target instanceof HTMLElement &&
    target.closest("[data-testid=ledger-brush]") !== null;
  let mode: Mode = "pan";
  let start = props.window;
  if (handle === "from" || handle === "to") mode = handle;
  else if (!inside) {
    start = centreWindow(props.window, timeAt(event.clientX), props.range);
    emit("update:window", start);
  }
  drag = { mode, startX: event.clientX, start };
  track.value?.setPointerCapture(event.pointerId);
}
function onMove(event: PointerEvent): void {
  if (drag === null) return;
  const box = track.value?.getBoundingClientRect();
  if (box === undefined || box.width === 0) return;
  const delta = ((event.clientX - drag.startX) / box.width) * span.value;
  if (drag.mode === "pan") {
    emit("update:window", panWindow(drag.start, delta, props.range));
  } else {
    const at = drag.start[drag.mode] + delta;
    emit("update:window", resizeWindow(drag.start, drag.mode, at, props.range));
  }
}
function onUp(): void {
  drag = null;
}
function onKey(event: KeyboardEvent): void {
  if (event.key !== "ArrowLeft" && event.key !== "ArrowRight") return;
  event.preventDefault();
  const quarter = (props.window.to - props.window.from) / 4;
  emit(
    "update:window",
    panWindow(
      props.window,
      event.key === "ArrowLeft" ? -quarter : quarter,
      props.range,
    ),
  );
}
</script>

<template>
  <div
    class="relative px-3 pt-2.5 md:pl-[92px]"
    data-testid="ledger-overview"
    :aria-busy="skeleton"
  >
    <div
      class="mb-1.5 text-xs leading-tight text-muted-foreground md:absolute md:top-2.5 md:left-3 md:mb-0 md:w-[72px]"
    >
      <div>Whole chain</div>
      <div
        v-if="buckets !== null"
        class="tabular-nums"
        data-testid="ledger-overview-total"
      >
        {{ total.toLocaleString("en-US") }} events
      </div>
    </div>
    <div
      ref="track"
      class="relative h-12 touch-none select-none"
      @pointerdown="onDown"
      @pointermove="onMove"
      @pointerup="onUp"
      @pointercancel="onUp"
    >
      <div
        v-if="buckets === null"
        class="absolute inset-0 flex items-end gap-px"
        data-testid="ledger-overview-skeleton"
        aria-hidden="true"
      >
        <span
          v-for="n in SKELETON_BARS"
          :key="n"
          class="min-w-0 flex-1 animate-pulse rounded-t-[1.5px] bg-muted motion-reduce:animate-none"
          :style="{ height: `${20 + ((n * 37) % 70)}%` }"
        />
      </div>
      <template v-else>
        <div class="pointer-events-none absolute inset-0 flex items-end gap-px">
          <span
            v-for="(b, i) in buckets"
            :key="i"
            class="min-w-0 flex-1 rounded-t-[1.5px] bg-muted-foreground/30"
            data-testid="ledger-overview-bar"
            :data-events="b.events"
            :style="{ height: `${barHeight(b.events, max)}%` }"
          />
        </div>
        <div
          class="pointer-events-none absolute inset-0 flex items-end gap-px"
          :style="{
            clipPath: `inset(0 ${Math.max(0, 100 - left - width)}% 0 ${Math.max(0, left)}%)`,
          }"
          aria-hidden="true"
        >
          <span
            v-for="(b, i) in buckets"
            :key="i"
            class="min-w-0 flex-1 rounded-t-[1.5px] bg-primary"
            :style="{ height: `${barHeight(b.events, max)}%` }"
          />
        </div>
        <div
          class="pointer-events-none absolute inset-y-0 left-0 bg-card/45"
          :style="{ width: `${Math.max(0, left)}%` }"
          aria-hidden="true"
        />
        <div
          class="pointer-events-none absolute inset-y-0 right-0 bg-card/45"
          :style="{ width: `${Math.max(0, 100 - left - width)}%` }"
          aria-hidden="true"
        />
        <div
          v-if="breakAt !== null"
          class="pointer-events-none absolute inset-y-0 w-0.5 -translate-x-1/2 bg-destructive"
          :style="{ left: `${breakAt}%` }"
          data-testid="ledger-overview-break"
          aria-label="The chain breaks here"
        />
      </template>
      <div
        v-if="buckets !== null"
        class="absolute -inset-y-[3px] cursor-grab rounded-md border-[1.5px] border-primary bg-primary/10 outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50 active:cursor-grabbing"
        :style="{
          left: `${left}%`,
          width: `${width}%`,
          minWidth: `${BRUSH_MIN_PX}px`,
        }"
        role="slider"
        tabindex="0"
        aria-label="Visible range of the chain"
        :aria-valuemin="range.from"
        :aria-valuemax="range.to"
        :aria-valuenow="window.from"
        :aria-valuetext="valueText"
        data-testid="ledger-brush"
        @keydown="onKey"
      >
        <span
          class="absolute top-1/2 -left-1.5 flex h-[26px] w-2.5 -translate-y-1/2 cursor-ew-resize items-center justify-center rounded bg-primary"
          data-handle="from"
          data-testid="ledger-brush-handle-left"
        />
        <span
          class="absolute top-1/2 -right-1.5 flex h-[26px] w-2.5 -translate-y-1/2 cursor-ew-resize items-center justify-center rounded bg-primary"
          data-handle="to"
          data-testid="ledger-brush-handle-right"
        />
      </div>
    </div>
    <div
      class="relative h-[22px] text-[11px] text-muted-foreground"
      aria-hidden="true"
    >
      <span
        v-for="t in ticks"
        :key="t.at"
        class="absolute top-1 -translate-x-1/2 whitespace-nowrap"
        :style="{ left: `${t.at * 100}%` }"
        >{{ t.label }}</span
      >
    </div>
  </div>
</template>
