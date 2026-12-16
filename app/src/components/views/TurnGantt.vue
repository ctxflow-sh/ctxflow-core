<script setup lang="ts">
/**
 * The timeline of a turn: one row per span below the turn's root, indented by depth, with a bar on a
 * shared elapsed axis. A row selects its span (the detail panel). Same marks as the trace explorer:
 * bar, instant for a zero duration, "No timing" when the span has no times.
 */
import { computed } from "vue";
import { axisTicks, formatElapsed } from "@/lib/span-timeline";
import { turnTimeline, type TurnSpan } from "@/lib/turn-gantt";

const props = defineProps<{
  spans: TurnSpan[];
  /** Span ref of the selected row. */
  selected: string | null;
}>();
const emit = defineEmits<{ select: [spanRef: string] }>();

const timeline = computed(() => turnTimeline(props.spans));
const ticks = computed(() => axisTicks(timeline.value.extentMs));
const durationLabel = (s: TurnSpan): string =>
  s.durationMs === null ? "—" : formatElapsed(s.durationMs);
</script>

<template>
  <div class="min-w-80 text-[13px]" role="list" data-testid="turn-gantt">
    <div
      class="sticky top-0 z-10 grid grid-cols-[minmax(8rem,14rem)_minmax(8rem,1fr)] lg:grid-cols-[minmax(10rem,18rem)_minmax(12rem,1fr)_5.5rem] border-b border-border bg-background text-xs text-muted-foreground"
      aria-hidden="true"
    >
      <span class="px-3.5 py-1">Span</span>
      <span class="relative h-6">
        <span
          v-for="tick in ticks"
          :key="tick.pct"
          :class="['absolute top-1 whitespace-nowrap tabular-nums', tick.shift]"
          :style="{ left: `${tick.pct}%` }"
          >{{ tick.label }}</span
        >
      </span>
      <span class="hidden px-3.5 py-1 text-right lg:block">Duration</span>
    </div>
    <div v-for="row in timeline.rows" :key="row.span.spanRef" role="listitem">
      <button
        type="button"
        class="grid h-7 w-full grid-cols-[minmax(8rem,14rem)_minmax(8rem,1fr)] lg:grid-cols-[minmax(10rem,18rem)_minmax(12rem,1fr)_5.5rem] items-center border-b border-l-2 border-border/60 text-left outline-none hover:bg-accent/40 focus-visible:bg-accent/40"
        :class="
          selected === row.span.spanRef
            ? 'border-l-primary bg-accent/60'
            : 'border-l-transparent'
        "
        :aria-current="selected === row.span.spanRef ? 'true' : undefined"
        :title="row.span.name"
        :data-span-ref="row.span.spanRef"
        :data-mark="row.mark"
        data-testid="gantt-row"
        @click="emit('select', row.span.spanRef)"
      >
        <span
          class="flex min-w-0 items-baseline gap-2 pr-2"
          :style="{ paddingLeft: `${0.875 + row.span.depth * 0.75}rem` }"
        >
          <span class="truncate">{{ row.span.name || "—" }}</span>
          <span
            v-if="row.span.serviceName"
            class="hidden truncate text-xs text-muted-foreground xl:inline"
            >{{ row.span.serviceName }}</span
          >
          <span
            v-if="row.span.status === 'error'"
            class="shrink-0 text-xs text-destructive"
            >Error</span
          >
        </span>
        <span
          class="relative h-full bg-[linear-gradient(to_right,var(--border)_1px,transparent_1px)] bg-[length:25%_100%]"
        >
          <span
            v-if="row.mark === 'bar'"
            class="absolute top-1/2 h-2.5 min-w-0.5 -translate-y-1/2 rounded-sm"
            :class="
              row.span.status === 'error'
                ? 'bg-destructive'
                : selected === row.span.spanRef
                  ? 'bg-primary'
                  : 'bg-primary/60'
            "
            :style="{ left: `${row.leftPct}%`, width: `${row.widthPct}%` }"
            data-testid="gantt-bar"
          />
          <span
            v-else-if="row.mark === 'instant'"
            class="absolute top-1/2 size-2.5 -translate-x-1/2 -translate-y-1/2 rotate-45 border-2 bg-background"
            :class="
              row.span.status === 'error'
                ? 'border-destructive'
                : 'border-primary'
            "
            :style="{ left: `${row.leftPct}%` }"
          />
          <span
            v-else
            class="absolute inset-y-0 left-3 flex items-center text-xs text-muted-foreground italic"
            >No timing</span
          >
        </span>
        <span
          class="hidden px-3.5 text-right text-xs whitespace-nowrap tabular-nums lg:block"
          >{{ durationLabel(row.span) }}</span
        >
      </button>
    </div>
  </div>
</template>
