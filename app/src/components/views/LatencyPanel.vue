<script setup lang="ts">
/**
 * Latency per day of turns or of model calls. With `controls` it has the switch between the two, the line
 * buttons and the link to the Latency tab.
 */
import { computed } from "vue";
import { RouterLink, type RouteLocationRaw } from "vue-router";
import { LineBandChart } from "@/components/charts/lazy";
import ChartBlock from "@/components/views/ChartBlock.vue";
import LatencyLines from "@/components/views/LatencyLines.vue";
import type {
  AnalyticsLatency as Latency,
  AnalyticsModelCallMetricsBody as CallMetrics,
  AnalyticsTurnMetricsBody as TurnMetrics,
} from "@/generated/api/types.gen";
import {
  LATENCY_LINES,
  type LatencyLineKey,
  type LatencyMetric,
} from "@/lib/latency-lines";
import {
  durationAxisMax,
  byDay,
  dayLabels,
  daysOf,
  formatCount,
  formatDuration,
  formatDurationTick,
  outsideNote,
  unmeasuredGap,
  type BlockRead,
} from "@/lib/overview";

const props = defineProps<{
  metric: LatencyMetric;
  turns: BlockRead<TurnMetrics>;
  calls: BlockRead<CallMetrics>;
  /** Days of the axes before the answer: those of the figures on screen, else of the range asked for. */
  requestedDays: string[];
  height: number;
  testid: string;
  /** The controls of Overview: the switch, the line buttons and the link to the Latency tab. */
  controls?: { to: RouteLocationRaw };
}>();
const lines = defineModel<LatencyLineKey[]>("lines", { required: true });
const emit = defineEmits<{ metric: [LatencyMetric] }>();

const METRICS = [
  { id: "turn", label: "Turn", subject: "Turn", units: "turns" },
  {
    id: "model-call",
    label: "Model call",
    subject: "Model call",
    units: "calls",
  },
] as const;

const words = computed(
  () => METRICS.find((m) => m.id === props.metric) ?? METRICS[0],
);
const read = computed(() =>
  props.metric === "turn" ? props.turns : props.calls,
);
const data = computed(() =>
  props.metric === "turn" ? props.turns.data : props.calls.data,
);
const figure = computed(() => data.value?.total.latency);

const state = computed(() => {
  if (read.value.failed) return "failed";
  if (!figure.value) return "pending";
  return figure.value.status === "unavailable" ? "unavailable" : "ready";
});
const days = computed(() =>
  data.value ? daysOf(data.value.window) : props.requestedDays,
);
const labels = computed(() => dayLabels(days.value));

const perDay = computed(() => {
  const rows: ReadonlyArray<{ day: string; latency: Latency | null }> =
    data.value?.days ?? [];
  return byDay(days.value, rows, (d) => d.latency, undefined);
});
const series = computed(() =>
  LATENCY_LINES.filter((l) => lines.value.includes(l.key)).map((l) => ({
    key: l.key,
    label: l.label,
    color: l.color,
    width: l.width,
    dash: l.dash === undefined ? undefined : [...l.dash],
    values: perDay.value.map((d) => d && d[l.field]),
  })),
);
/** The space between the minimum and the maximum, when both are drawn. */
const band = computed(() => {
  const lower = series.value.find((s) => s.key === "min");
  const upper = series.value.find((s) => s.key === "max");
  return lower && upper
    ? { lower: lower.values, upper: upper.values, color: "var(--series-1)" }
    : undefined;
});
const max = computed(() =>
  durationAxisMax(series.value.flatMap((s) => s.values)),
);

const gap = computed(() =>
  props.metric === "model-call" && props.calls.data
    ? unmeasuredGap(
        days.value,
        props.turns.data?.days ?? null,
        props.calls.data.days,
      )
    : undefined,
);

/** On the Latency tab each chart says it; Overview says it once, under all its charts. */
const outside = computed(() => {
  if (props.controls) return null;
  const n = data.value?.total.startedOutside ?? 0;
  return props.metric === "turn" ? outsideNote(n, 0) : outsideNote(0, n);
});

/** How much of the units carry a duration, when not all of them. */
const coverage = computed(() => {
  const f = figure.value;
  return f?.status === "partial"
    ? `from ${formatCount(f.value.measured)} of ${formatCount(f.value.of)} ${words.value.units}`
    : null;
});

const name = computed(() => {
  const value = figure.value?.value;
  const span = `${labels.value[0] ?? ""} to ${labels.value.at(-1) ?? ""}`;
  const title = `${words.value.subject} latency per day, ${span}`;
  return value
    ? `${title}: average ${formatDuration(value.avgMs)}, minimum ${formatDuration(value.minMs)}, maximum ${formatDuration(value.maxMs)}, p95 ${formatDuration(value.p95Ms)}, p99 ${formatDuration(value.p99Ms)}`
    : title;
});

/** The switch and the buttons wait for the first answer: there is nothing to draw with them yet. */
const waiting = computed(
  () =>
    !props.turns.data &&
    !props.calls.data &&
    !props.turns.failed &&
    !props.calls.failed,
);
</script>

<template>
  <ChartBlock
    :title="controls ? 'Latency' : words.label"
    :state="state"
    :height="height"
    :labels="labels"
    :what="metric === 'turn' ? 'the turns' : 'the model calls'"
    :reason="figure?.status === 'unavailable' ? figure.reason : null"
    :quiet="controls !== undefined"
    :note="outside"
    @retry="read.retry()"
  >
    <template #actions>
      <span v-if="coverage" data-testid="latency-coverage">{{ coverage }}</span>
      <RouterLink
        v-if="controls"
        :to="controls.to"
        class="text-primary underline-offset-2 hover:underline"
        data-testid="latency-more"
        >Latency →</RouterLink
      >
    </template>
    <template v-if="controls" #controls>
      <div class="flex flex-wrap items-center">
        <div
          class="ml-3.5 inline-flex overflow-hidden rounded-md border border-border"
          role="group"
          aria-label="Latency of"
        >
          <button
            v-for="m in METRICS"
            :key="m.id"
            type="button"
            class="px-2.5 py-1 text-xs outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50 focus-visible:ring-inset disabled:opacity-55"
            :class="
              metric === m.id
                ? 'bg-accent text-accent-foreground'
                : 'text-muted-foreground'
            "
            :disabled="waiting"
            :aria-pressed="metric === m.id"
            :data-testid="`latency-metric-${m.id}`"
            @click="emit('metric', m.id)"
          >
            {{ m.label }}
          </button>
        </div>
        <LatencyLines v-model="lines" :disabled="waiting" />
      </div>
    </template>
    <template #default="plot">
      <LineBandChart
        :name="name"
        :labels="labels"
        :height="plot.height"
        :max="max"
        :format="formatDuration"
        :axis-format="formatDurationTick"
        :gap="gap"
        :series="series"
        :band="band"
        testid-prefix="latency-series"
        :data-testid="testid"
        :data-metric="metric"
      />
    </template>
  </ChartBlock>
</template>
