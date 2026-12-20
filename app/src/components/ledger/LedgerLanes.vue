<script setup lang="ts">
/**
 * The lanes of the ledger timeline: a ruler and one lane per event kind, the events as marks (or as
 * blocks at deep zoom) and the chain thread through them. Drag to pan, wheel or + - to zoom, the
 * arrows open the previous or next event. With too many events in the window it shows their
 * density instead. It draws what `layoutLanes` returns and asks its parent to move the window.
 */
import { useElementSize } from "@vueuse/core";
import { computed, onScopeDispose, ref, watch } from "vue";
import LedgerKindGlyph from "@/components/ledger/LedgerKindGlyph.vue";
import { shortHash } from "@/lib/format";
import {
  BLOCK_H,
  BLOCK_W,
  FLOOR_STUB_PX,
  LANE_KINDS,
  RULER_PX,
  layoutLanes,
  type LaneMark,
  type LaneView,
} from "@/lib/ledger-lanes";
import {
  DENSE_LIMIT,
  barHeight,
  panWindow,
  tickLabel,
  tickStep,
  ticksOf,
  zoomWindow,
  type TimeWindow,
} from "@/lib/ledger-timeline";
import type { LedgerTimelineBucketBody } from "@/generated/api/types.gen";

const props = defineProps<
  LaneView & {
    /** The buckets of the window, for the density. */
    buckets: LedgerTimelineBucketBody[];
  }
>();
const emit = defineEmits<{
  "update:window": [TimeWindow];
  open: [seq: number];
  step: [direction: "prev" | "next"];
  viewTable: [];
  resize: [width: number];
}>();

const GLYPH_CLASS = {
  span: "h-5 w-[3px] rounded-sm",
  resource: "size-[9px] rounded-xs",
  scope: "size-[9px] rotate-45 rounded-[1px]",
} as const;
/** A press that moves this many pixels or less is a click. */
const CLICK_SLOP_PX = 3;

const stage = ref<HTMLElement | null>(null);
const { width } = useElementSize(stage);
const span = computed(() => props.window.to - props.window.from);
const ready = computed(() => width.value > 0 && span.value > 0);
const dense = computed(
  () => props.recorded !== null && props.recorded > DENSE_LIMIT,
);
const layout = computed(() =>
  layoutLanes({
    events: dense.value ? [] : props.events,
    window: props.window,
    width: Math.max(width.value, 1),
    openSeq: props.openSeq,
    brokenSeq: props.brokenSeq,
    headSeq: props.headSeq,
    floor: props.floor,
    oldestSeq: props.oldestSeq,
  }),
);
const height = computed(
  () => RULER_PX + LANE_KINDS.length * layout.value.laneHeight,
);
const ticks = computed(() => {
  if (!ready.value) return [];
  const step = tickStep(span.value, width.value);
  return ticksOf(props.window, step).map((t) => ({
    t,
    x: ((t - props.window.from) / span.value) * width.value,
    label: tickLabel(t, step),
  }));
});
const histogramMax = computed(() =>
  Math.max(0, ...props.buckets.map((b) => b.events)),
);
const playheadX = computed(() => {
  if (!ready.value || props.openSeq === null) return null;
  const known = layout.value.xOf.get(props.openSeq);
  const x =
    known ??
    (props.openTime === null
      ? null
      : ((props.openTime - props.window.from) / span.value) * width.value);
  return x !== null && x >= 0 && x <= width.value ? x : null;
});
const playheadShift = computed(() => {
  const x = playheadX.value ?? 0;
  if (x < 24) return "0%";
  return x > width.value - 24 ? "-100%" : "-50%";
});
const empty = computed(
  () =>
    !props.skeleton &&
    !dense.value &&
    !props.loading &&
    props.recorded === 0 &&
    layout.value.marks.length === 0,
);

// The parent needs the width to size "Zoom to event".
watch(width, (w) => emit("resize", w), { immediate: true });

function set(next: TimeWindow): void {
  emit("update:window", next);
}
function centre(): number {
  return (props.window.from + props.window.to) / 2;
}
function markOpen(mark: LaneMark): boolean {
  return props.openSeq === mark.seq;
}

// Dragging: the press is followed on the window from the first pixel, so a drag that starts on a mark
// (or leaves the lanes) pans; one that moves more than the slop swallows the click.
let press: { x: number; start: TimeWindow; moved: boolean } | null = null;
let swallow = false;
const dragging = ref(false);
function onDown(event: PointerEvent): void {
  if (event.button !== 0 || !ready.value) return;
  press = { x: event.clientX, start: props.window, moved: false };
  window.addEventListener("pointermove", onMove);
  window.addEventListener("pointerup", onUp);
  window.addEventListener("pointercancel", onUp);
}
function onMove(event: PointerEvent): void {
  if (press === null) return;
  const dx = event.clientX - press.x;
  if (!press.moved && Math.abs(dx) > CLICK_SLOP_PX) {
    press.moved = true;
    dragging.value = true;
  }
  if (press.moved) {
    set(panWindow(press.start, (-dx / width.value) * span.value, props.range));
  }
}
function onUp(): void {
  if (press?.moved) {
    swallow = true;
    setTimeout(() => (swallow = false), 0);
  }
  endPress();
}
function endPress(): void {
  press = null;
  dragging.value = false;
  window.removeEventListener("pointermove", onMove);
  window.removeEventListener("pointerup", onUp);
  window.removeEventListener("pointercancel", onUp);
}
onScopeDispose(endPress);
function onClickCapture(event: MouseEvent): void {
  if (!swallow) return;
  event.stopPropagation();
  event.preventDefault();
  swallow = false;
}
function onWheel(event: WheelEvent): void {
  if (!ready.value) return;
  if (Math.abs(event.deltaX) > Math.abs(event.deltaY)) {
    set(
      panWindow(
        props.window,
        (event.deltaX / width.value) * span.value,
        props.range,
      ),
    );
    return;
  }
  const box = stage.value?.getBoundingClientRect();
  const share =
    box === undefined ? 0.5 : (event.clientX - box.left) / box.width;
  const anchor = props.window.from + share * span.value;
  set(
    zoomWindow(
      props.window,
      Math.exp(event.deltaY * 0.0018),
      anchor,
      props.range,
    ),
  );
}
function onKey(event: KeyboardEvent): void {
  if (event.ctrlKey || event.metaKey || event.altKey) return;
  const key = event.key;
  if (key === "ArrowLeft" || key === "ArrowRight") {
    event.preventDefault();
    if (event.shiftKey) {
      const tenth = (key === "ArrowLeft" ? -0.1 : 0.1) * span.value;
      set(panWindow(props.window, tenth, props.range));
    } else emit("step", key === "ArrowLeft" ? "prev" : "next");
  } else if (key === "+" || key === "=") {
    event.preventDefault();
    set(zoomWindow(props.window, 0.5, centre(), props.range));
  } else if (key === "-") {
    event.preventDefault();
    set(zoomWindow(props.window, 2, centre(), props.range));
  }
}
</script>

<template>
  <div
    class="grid grid-cols-[64px_1fr] outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50 focus-visible:ring-inset md:grid-cols-[92px_1fr]"
    role="region"
    tabindex="0"
    aria-label="Event lanes and chain. Left and right arrows open the previous or next event; plus and minus zoom; drag to move in time."
    :aria-busy="loading || skeleton"
    data-testid="ledger-lanes"
    :data-from="new Date(window.from).toISOString()"
    :data-to="new Date(window.to).toISOString()"
    @keydown="onKey"
  >
    <div class="z-[2] border-r border-border bg-card">
      <div
        class="flex items-center px-2 text-[11px] text-muted-foreground md:px-3"
        :style="{ height: `${RULER_PX}px` }"
      >
        Received
      </div>
      <div
        v-for="kind in LANE_KINDS"
        :key="kind"
        class="flex flex-col justify-center border-t border-border px-2 text-xs capitalize md:px-3 md:text-[13px]"
        :style="{ height: `${layout.laneHeight}px` }"
        :data-testid="`ledger-lane-${kind}`"
        :data-count="dense || skeleton ? undefined : layout.counts[kind]"
      >
        {{ kind }}
        <small
          v-if="!dense && !skeleton"
          class="text-[11px] text-muted-foreground tabular-nums"
          >{{ layout.counts[kind] }}</small
        >
      </div>
    </div>
    <div
      ref="stage"
      :class="[
        'relative touch-none overflow-hidden select-none',
        dragging ? 'cursor-grabbing' : 'cursor-grab',
      ]"
      :style="{ height: `${height}px` }"
      @pointerdown="onDown"
      @click.capture="onClickCapture"
      @wheel.prevent="onWheel"
    >
      <div
        v-if="skeleton"
        class="absolute inset-x-0 bottom-0 animate-pulse bg-muted/60 motion-reduce:animate-none"
        :style="{ top: `${RULER_PX}px` }"
        aria-hidden="true"
      />
      <template v-else-if="ready">
        <div
          v-if="loading"
          class="absolute inset-x-0 top-0 z-[4] h-0.5 animate-pulse bg-primary/60 motion-reduce:animate-none"
          data-testid="ledger-lanes-loading"
        />
        <div
          class="absolute inset-x-0 top-0 border-b border-border"
          :style="{ height: `${RULER_PX}px` }"
          aria-hidden="true"
        >
          <span
            v-for="tick in ticks"
            :key="tick.t"
            class="absolute inset-y-0 border-l border-border"
            :style="{ left: `${tick.x}px` }"
          >
            <span
              class="absolute top-1 left-1.5 text-[11px] whitespace-nowrap text-muted-foreground tabular-nums"
              >{{ tick.label }}</span
            >
          </span>
        </div>
        <span
          v-for="tick in ticks"
          :key="`g${tick.t}`"
          class="pointer-events-none absolute w-px bg-border/60"
          :style="{ left: `${tick.x}px`, top: `${RULER_PX}px`, bottom: 0 }"
          aria-hidden="true"
        />
        <span
          v-for="(lane, i) in LANE_KINDS"
          :key="`b${lane}`"
          class="pointer-events-none absolute inset-x-0 border-t border-border"
          :style="{ top: `${RULER_PX + i * layout.laneHeight}px` }"
          aria-hidden="true"
        />
        <span
          v-for="slot in layout.slots"
          :key="`s${slot.x}`"
          class="pointer-events-none absolute border-x border-dashed border-border bg-muted/70"
          :style="{
            left: `${slot.x}px`,
            width: `${slot.width}px`,
            top: `${RULER_PX}px`,
            bottom: 0,
          }"
          aria-hidden="true"
        />

        <template v-if="dense">
          <div
            class="pointer-events-none absolute inset-x-0 bottom-0 flex items-end gap-px pt-2"
            :style="{ top: `${RULER_PX}px` }"
            aria-hidden="true"
          >
            <span
              v-for="(b, i) in buckets"
              :key="i"
              class="min-w-0 flex-1 rounded-t-sm bg-primary/30"
              :style="{ height: `${barHeight(b.events, histogramMax)}%` }"
            />
          </div>
          <div
            class="absolute top-[86px] left-1/2 z-[2] max-w-[92%] -translate-x-1/2 -translate-y-1/2 rounded-[10px] border border-border bg-popover px-3 py-2 text-center text-xs shadow-lg"
            data-testid="ledger-lanes-dense"
          >
            <b class="font-semibold tabular-nums"
              >{{ (recorded ?? 0).toLocaleString("en-US") }} events</b
            >
            recorded in this range. Zoom in to {{ DENSE_LIMIT }} events or fewer
            to see each event and the chain.
            <button
              type="button"
              class="ml-1 text-primary hover:underline"
              data-testid="ledger-lanes-dense-table"
              @click="emit('viewTable')"
            >
              View in the table
            </button>
          </div>
        </template>
        <template v-else>
          <p
            v-if="empty"
            class="pointer-events-none absolute inset-x-0 top-[86px] -translate-y-1/2 text-center text-xs text-muted-foreground"
            data-testid="ledger-lanes-empty"
          >
            No events were recorded in this range.
          </p>
          <svg
            class="pointer-events-none absolute top-0 left-0 overflow-visible"
            :width="width"
            :height="height"
            aria-hidden="true"
          >
            <path
              v-for="link in layout.links"
              :key="link.key"
              :d="link.d"
              fill="none"
              :class="[
                '[pointer-events:stroke]',
                link.state === 'hot' && 'stroke-primary',
                link.state === 'normal' && 'stroke-primary/55',
                link.state === 'broken' && 'stroke-destructive',
              ]"
              :stroke-width="link.state === 'hot' ? 2.5 : 1.5"
              :stroke-dasharray="
                link.state === 'broken'
                  ? '5 4'
                  : link.hidden > 0
                    ? '2 4'
                    : undefined
              "
              data-testid="ledger-thread-link"
              :data-older="link.older"
              :data-newer="link.newer"
              :data-state="link.state"
            >
              <title>{{ link.title }}</title>
            </path>
            <line
              v-for="stub in layout.stubs"
              :key="stub.side"
              :x1="stub.edge"
              :y1="stub.y"
              :x2="
                stub.x +
                (stub.side === 'left' ? -1 : 1) *
                  (layout.blocks ? BLOCK_W / 2 : 0)
              "
              :y2="stub.y"
              class="stroke-primary/55"
              stroke-width="1.5"
              stroke-dasharray="3 4"
            />
            <line
              v-if="layout.floorStub !== null"
              :x1="
                layout.floorStub.x -
                (layout.blocks ? BLOCK_W / 2 : 0) -
                FLOOR_STUB_PX
              "
              :y1="layout.floorStub.y"
              :x2="layout.floorStub.x - (layout.blocks ? BLOCK_W / 2 : 0)"
              :y2="layout.floorStub.y"
              class="stroke-muted-foreground"
              stroke-width="1.5"
              stroke-dasharray="4 4"
            />
          </svg>
          <span
            v-for="stub in layout.stubs"
            :key="`c${stub.side}`"
            :class="[
              'pointer-events-none absolute text-[11px] text-muted-foreground',
              stub.side === 'left' ? 'left-1.5' : 'right-1.5',
            ]"
            :style="{ top: `${stub.y - 16}px` }"
            data-testid="ledger-continues"
            :data-side="stub.side"
            >{{ stub.side === "left" ? "← continues" : "continues →" }}</span
          >
          <div
            v-if="layout.floorStub !== null"
            :class="[
              'absolute rounded-[7px] border-[1.5px] border-dashed border-muted-foreground bg-card px-[7px] py-[3px] text-[11px] leading-snug whitespace-nowrap text-muted-foreground',
              layout.floorStub.x - FLOOR_STUB_PX < 220
                ? '-translate-y-[calc(100%+8px)]'
                : '-translate-x-full -translate-y-1/2',
            ]"
            :style="{
              left: `${layout.floorStub.x - (layout.blocks ? BLOCK_W / 2 : 0) - FLOOR_STUB_PX}px`,
              top: `${layout.floorStub.y}px`,
            }"
            :title="`Stored floor: seq ${layout.floorStub.floor.seq}, hash ${layout.floorStub.floor.hash}. The events up to it were removed by the retention.`"
            data-testid="ledger-floor-stub"
          >
            <b class="font-semibold text-foreground"
              >Floor {{ layout.floorStub.floor.seq }}</b
            >
            <code class="font-mono">{{
              shortHash(layout.floorStub.floor.hash)
            }}</code>
            <br />removed by retention
          </div>
          <template v-if="layout.blocks">
            <span
              v-for="link in layout.links"
              :key="`h${link.key}`"
              :class="[
                'pointer-events-none absolute -translate-x-1/2 -translate-y-1/2 rounded-md border bg-card px-[5px] py-[3px] font-mono text-[11px] leading-none whitespace-nowrap',
                link.state === 'hot' && 'border-primary text-foreground',
                link.state === 'normal' &&
                  'border-border text-muted-foreground',
                link.state === 'broken' &&
                  'border-destructive text-destructive',
              ]"
              :style="{ left: `${link.mid.x}px`, top: `${link.mid.y}px` }"
              data-testid="ledger-link-hash"
              >{{ shortHash(link.olderHash) }}</span
            >
          </template>
          <span
            v-if="playheadX !== null"
            class="pointer-events-none absolute inset-y-0 w-0 border-l-[1.5px] border-primary"
            :style="{ left: `${playheadX}px` }"
            data-testid="ledger-playhead"
            aria-hidden="true"
          >
            <span
              class="absolute top-1 left-0 z-[3] rounded-md bg-primary px-1.5 py-px text-[11px] font-semibold whitespace-nowrap text-primary-foreground tabular-nums"
              :style="{ transform: `translateX(${playheadShift})` }"
              >{{ openSeq }}</span
            >
          </span>
          <template v-if="layout.blocks">
            <button
              v-for="mark in layout.marks"
              :key="mark.key"
              type="button"
              :class="[
                'absolute z-[1] flex flex-col justify-center gap-0.5 rounded-[10px] border bg-card px-2 py-1 text-left hover:bg-accent focus-visible:ring-[3px] focus-visible:ring-ring/50 focus-visible:outline-none',
                mark.redacted && 'border-dashed',
                markOpen(mark)
                  ? 'border-primary shadow-[var(--brand-glow)]'
                  : mark.seq === brokenSeq
                    ? 'border-destructive'
                    : 'border-border',
              ]"
              :style="{
                left: `${mark.x - BLOCK_W / 2}px`,
                top: `${mark.y - BLOCK_H / 2}px`,
                width: `${BLOCK_W}px`,
                height: `${BLOCK_H}px`,
              }"
              :aria-label="mark.label"
              data-testid="ledger-block"
              :data-seq="mark.seq"
              :data-kind="mark.kind"
              :data-redacted="mark.redacted ? 'true' : 'false'"
              :data-open="markOpen(mark) ? 'true' : 'false'"
              :data-count="mark.count"
              @click="emit('open', mark.seq)"
            >
              <span
                class="flex items-center gap-1.5 text-[13px] font-semibold tabular-nums"
              >
                <LedgerKindGlyph :kind="mark.kind" :erased="mark.redacted" />
                {{ mark.seq }}
                <small
                  v-if="mark.seq === headSeq"
                  class="ml-auto text-[10.5px] font-medium text-muted-foreground"
                  >Head</small
                >
              </span>
              <code class="font-mono text-[11.5px] text-muted-foreground"
                >{{ shortHash(mark.hash)
                }}<span v-if="mark.redacted" class="font-sans">
                  erased</span
                ></code
              >
            </button>
          </template>
          <template v-else>
            <button
              v-for="mark in layout.marks"
              :key="mark.key"
              type="button"
              class="group absolute z-[1] flex h-[30px] w-3.5 -translate-x-1/2 -translate-y-1/2 items-center justify-center p-0 focus-visible:ring-[3px] focus-visible:ring-ring/50 focus-visible:outline-none"
              :style="{ left: `${mark.x}px`, top: `${mark.y}px` }"
              :aria-label="mark.label"
              data-testid="ledger-mark"
              :data-seq="mark.seq"
              :data-kind="mark.kind"
              :data-redacted="mark.redacted ? 'true' : 'false'"
              :data-open="markOpen(mark) ? 'true' : 'false'"
              :data-count="mark.count"
              @click="emit('open', mark.seq)"
            >
              <i
                :class="[
                  'block transition-transform motion-reduce:transition-none',
                  GLYPH_CLASS[mark.kind],
                  mark.redacted
                    ? 'bg-transparent outline-[1.5px] -outline-offset-[1.5px] outline-muted-foreground outline-dashed'
                    : mark.seq === brokenSeq
                      ? 'bg-destructive'
                      : 'bg-primary',
                  markOpen(mark) &&
                    'shadow-[var(--brand-glow),0_0_0_2px_var(--card),0_0_0_4px_var(--primary)]',
                ]"
              />
              <span
                v-if="mark.count > 1"
                class="pointer-events-none absolute top-1/2 left-[calc(50%+7px)] -translate-y-1/2 rounded-[3px] bg-card px-0.5 text-[10px] leading-tight text-muted-foreground tabular-nums"
                >{{ mark.count }}</span
              >
            </button>
          </template>
        </template>
      </template>
    </div>
  </div>
</template>
