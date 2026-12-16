<script setup lang="ts">
import { computed } from "vue";
import type { SpanSummary } from "#shared/trace-read";
import { formatElapsed, spanTimeline } from "@/lib/span-timeline";
const props = defineProps<{ spans: SpanSummary[]; selected: string }>();
const emit = defineEmits<{ select: [ref: string] }>();
const timeline = computed(() => spanTimeline(props.spans));
/** Axis ticks at quarters of the real elapsed extent; a single 0 when nothing elapsed. */
const ticks = computed(() =>
  (timeline.value.extentMs > 0 ? [0, 25, 50, 75, 100] : [0]).map((pct) => ({
    pct,
    label: formatElapsed((timeline.value.extentMs * pct) / 100),
  })),
);
function durationLabel(span: SpanSummary): string {
  return span.durationMs === null ? "—" : formatElapsed(span.durationMs);
}
function rowLabel(span: SpanSummary, offsetMs: number | null): string {
  const timing =
    offsetMs === null
      ? "timing unavailable"
      : `starts at ${formatElapsed(offsetMs)}, lasts ${durationLabel(span)}`;
  return `${span.name || "Unnamed span"}, ${span.serviceName ?? "no service"}, ${span.status}, ${timing}`;
}
</script>
<template>
  <section
    class="min-w-0 border-b border-border p-3"
    data-testid="trace-timeline"
  >
    <div class="mb-3 flex flex-wrap items-baseline justify-between gap-x-4">
      <h2 class="font-semibold">Execution timeline</h2>
      <p
        class="text-xs text-muted-foreground"
        data-testid="trace-timeline-extent"
      >
        Elapsed {{ formatElapsed(timeline.extentMs) }} from the first span start
      </p>
    </div>
    <div
      class="max-h-[28rem] overflow-auto rounded-md border lg:max-h-none"
      data-testid="trace-timeline-scroll"
    >
      <div class="min-w-[34rem] text-sm" role="list">
        <div
          class="sticky top-0 z-10 grid grid-cols-[minmax(8rem,14rem)_minmax(16rem,1fr)_6.5rem] border-b bg-background text-xs text-muted-foreground"
          aria-hidden="true"
        >
          <span class="px-3 py-1.5">Span</span>
          <span class="relative h-7" data-testid="trace-timeline-axis">
            <span
              v-for="tick in ticks"
              :key="tick.pct"
              class="absolute top-1.5 whitespace-nowrap tabular-nums"
              :class="
                tick.pct === 0
                  ? ''
                  : tick.pct === 100
                    ? '-translate-x-full'
                    : '-translate-x-1/2'
              "
              :style="{ left: `${tick.pct}%` }"
              >{{ tick.label }}</span
            >
          </span>
          <span class="px-3 py-1.5 text-right">Duration</span>
        </div>
        <div
          v-for="row in timeline.rows"
          :key="row.span.spanRef"
          role="listitem"
        >
          <button
            type="button"
            class="grid w-full grid-cols-[minmax(8rem,14rem)_minmax(16rem,1fr)_6.5rem] items-center border-b border-l-2 text-left last:border-b-0 hover:bg-accent focus-visible:ring-[3px] focus-visible:ring-ring/50 focus-visible:outline-none"
            :class="
              selected === row.span.spanRef
                ? 'border-l-primary bg-accent'
                : 'border-l-transparent'
            "
            :aria-current="selected === row.span.spanRef ? 'true' : undefined"
            :aria-label="rowLabel(row.span, row.offsetMs)"
            :title="row.span.name"
            :data-span-ref="row.span.spanRef"
            :data-mark="row.mark"
            data-testid="trace-timeline-row"
            @click="emit('select', row.span.spanRef)"
          >
            <span class="flex min-w-0 flex-col px-3 py-1.5">
              <span class="flex min-w-0 items-center gap-2">
                <span class="min-w-0 truncate">{{
                  row.span.name || "—"
                }}</span><span
                  v-if="row.span.status === 'error'"
                  class="shrink-0 text-xs text-destructive"
                  >Error</span
                >
              </span>
              <span class="truncate text-xs text-muted-foreground">{{
                row.span.serviceName ?? "—"
              }}</span>
            </span>
            <span
              class="relative h-full min-h-10 bg-[linear-gradient(to_right,var(--border)_1px,transparent_1px)] bg-[length:25%_100%]"
            >
              <span
                v-if="row.mark === 'bar'"
                class="absolute top-1/2 h-3 min-w-0.5 -translate-y-1/2 rounded-sm"
                :class="
                  row.span.status === 'error'
                    ? 'bg-destructive'
                    : selected === row.span.spanRef
                      ? 'bg-primary'
                      : 'bg-primary/60'
                "
                :style="{ left: `${row.leftPct}%`, width: `${row.widthPct}%` }"
                data-testid="trace-timeline-bar"
              /><span
                v-else-if="row.mark === 'instant'"
                class="absolute top-1/2 size-2.5 -translate-x-1/2 -translate-y-1/2 rotate-45 border-2 bg-card"
                :class="
                  row.span.status === 'error'
                    ? 'border-destructive'
                    : 'border-primary'
                "
                :style="{ left: `${row.leftPct}%` }"
                data-testid="trace-timeline-instant"
              /><span
                v-else
                class="absolute inset-y-0 left-3 flex items-center text-xs text-muted-foreground italic"
                data-testid="trace-timeline-unavailable"
                >No timing</span
              >
            </span>
            <span
              class="px-3 py-1.5 text-right text-xs whitespace-nowrap tabular-nums"
              data-testid="trace-timeline-duration"
              >{{ durationLabel(row.span) }}</span
            >
          </button>
        </div>
      </div>
    </div>
  </section>
</template>
