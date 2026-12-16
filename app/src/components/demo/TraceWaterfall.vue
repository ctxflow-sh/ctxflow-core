<script setup lang="ts">
/**
 * The spans of one entry as a waterfall: a time axis, one row per span in tree order, and a bar
 * placed by start and end. A bar grows in from the left when its row first appears; a span with
 * no end yet runs to the right edge with a moving edge.
 */
import { computed, reactive, watch } from "vue";
import { formatMs, MS_LIVE } from "@/lib/format";
import {
  waterfallExtent,
  type LiveRow,
  type LiveSpanKind,
} from "@/lib/live-trace";

const props = defineProps<{
  /** Id of the entry: it names the list in test ids. */
  entryId: string;
  rows: readonly LiveRow[];
  selectedId: string | null;
}>();
const emit = defineEmits<{ select: [id: string | null] }>();

const TICKS = [0, 1 / 3, 2 / 3, 1];
const MAX_INDENT = 6;
const MAX_STAGGER = 12;

const TAG_CLASS: Record<LiveSpanKind, string> = {
  agent: "bg-primary/15 text-primary",
  tool: "bg-warning/15 text-warning",
  mcp: "bg-warning/15 text-warning",
  retrieval: "bg-success/15 text-success",
  llm: "bg-accent text-accent-foreground",
  step: "bg-muted text-foreground",
  span: "bg-muted text-muted-foreground",
};
const BAR_CLASS: Record<LiveSpanKind, string> = {
  agent: "bg-primary",
  tool: "bg-warning",
  mcp: "bg-warning bg-[repeating-linear-gradient(135deg,transparent_0_3px,rgb(255_255_255/0.4)_3px_6px)]",
  retrieval: "bg-success",
  llm: "bg-chart-2",
  step: "bg-muted-foreground/70",
  span: "bg-muted-foreground/40",
};

/**
 * Grow-in delay of each row, fixed the first time the row is seen. The delay must not follow the
 * row's index: a span that arrives above it would change the delay of a finished animation, which
 * plays again (the bar collapses and grows back on every poll).
 */
const delays = new Map<string, number>();
watch(
  () => props.rows,
  (rows) => {
    let fresh = 0;
    for (const row of rows) {
      if (delays.has(row.id)) continue;
      delays.set(row.id, Math.min(fresh, MAX_STAGGER) * 35);
      fresh += 1;
    }
  },
  { immediate: true, flush: "sync" },
);

/** Rows whose grow-in has finished: they never get the animation class again, even if Vue moves their node. */
const grown = reactive(new Set<string>());

const extent = computed(() => waterfallExtent(props.rows));
const ticks = computed(() =>
  TICKS.map((t) => ({
    at: t * 100,
    label: formatMs(t * extent.value.total, MS_LIVE),
  })),
);

/** Left offset and width of a row's bar, in percent of the axis. */
function barOf(row: LiveRow): { left: string; width: string } {
  const { start, total } = extent.value;
  if (row.startMs === null || total === 0) return { left: "0%", width: "0%" };
  const left = ((row.startMs - start) / total) * 100;
  const end = row.endMs ?? start + total;
  const width = Math.max(((end - row.startMs) / total) * 100, 0.8);
  return { left: `${left}%`, width: `${Math.min(width, 100 - left)}%` };
}
</script>

<template>
  <div data-testid="trace-explorer-waterfall">
    <div
      class="grid grid-cols-[minmax(0,2fr)_minmax(0,3fr)_3.5rem] items-end gap-x-2 px-3 pb-1 font-mono text-[10px] text-muted-foreground"
      aria-hidden="true"
    >
      <span>span</span>
      <span class="relative h-3">
        <span
          v-for="(tick, i) in ticks"
          :key="tick.at"
          class="absolute whitespace-nowrap"
          :style="
            i === ticks.length - 1
              ? { right: '0' }
              : {
                  left: `${tick.at}%`,
                  transform: i === 0 ? 'none' : 'translateX(-50%)',
                }
          "
          >{{ tick.label }}</span
        >
      </span>
      <span class="text-right">time</span>
    </div>
    <ol class="relative" :data-testid="`live-trace-spans-${entryId}`">
      <li v-for="row in rows" :key="row.id">
        <button
          type="button"
          class="grid w-full grid-cols-[minmax(0,2fr)_minmax(0,3fr)_3.5rem] items-center gap-x-2 px-3 py-1 text-left hover:bg-accent/50 focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none"
          :class="row.id === selectedId ? 'bg-accent' : ''"
          :aria-pressed="row.id === selectedId"
          :title="row.detail ? `${row.name} · ${row.detail}` : row.name"
          :data-testid="`live-trace-span-${row.id}`"
          @click="emit('select', row.id === selectedId ? null : row.id)"
        >
          <span
            class="flex min-w-0 items-center gap-1.5"
            :style="{
              paddingLeft: `${Math.min(row.depth, MAX_INDENT) * 10}px`,
            }"
          >
            <span
              class="shrink-0 rounded px-1 font-mono text-[9px] leading-4 uppercase"
              :class="TAG_CLASS[row.kind]"
              >{{ row.kind }}</span
            >
            <span
              class="min-w-0 flex-1 truncate font-mono text-xs"
              :class="row.failed ? 'text-destructive' : ''"
              >{{ row.name }}</span
            >
          </span>
          <span class="relative h-3.5 rounded-sm bg-muted/60">
            <!-- The slot is placed (no transition: a growing axis must not animate every bar) and pulses; the bar inside grows in once. Separate elements so that
                 a span ending (the pulse stops) does not restart the grow-in. -->
            <span
              class="wf-slot absolute inset-y-0.5"
              :class="row.endMs === null ? 'wf-open' : ''"
              :style="barOf(row)"
            >
              <span
                class="block h-full w-full rounded-sm"
                :class="[
                  row.failed
                    ? 'bg-destructive ring-1 ring-destructive/40'
                    : BAR_CLASS[row.kind],
                  grown.has(row.id) ? '' : 'wf-bar',
                ]"
                :style="{ animationDelay: `${delays.get(row.id) ?? 0}ms` }"
                @animationend="grown.add(row.id)"
              />
            </span>
          </span>
          <span
            class="text-right font-mono text-[11px]"
            :class="row.failed ? 'text-destructive' : 'text-muted-foreground'"
            >{{ row.failed ? "error" : (row.duration ?? "…") }}</span
          >
        </button>
      </li>
    </ol>
  </div>
</template>

<style scoped>
.wf-bar {
  transform-origin: left center;
  animation: wf-grow 0.5s cubic-bezier(0.2, 0.8, 0.2, 1) backwards;
}
.wf-open {
  animation: wf-run 1.6s ease-in-out infinite;
}
@keyframes wf-grow {
  from {
    transform: scaleX(0);
    opacity: 0.4;
  }
}
@keyframes wf-run {
  50% {
    opacity: 0.7;
  }
}
@media (prefers-reduced-motion: reduce) {
  .wf-bar,
  .wf-open {
    animation: none;
    transition: none;
  }
}
</style>
