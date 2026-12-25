<script setup lang="ts">
/**
 * Latency per day of one metric, from its read. With `controls` it has the switch of Overview, the line buttons
 * and the link to the Latency tab.
 */
import { computed } from "vue";
import { RouterLink, type RouteLocationRaw } from "vue-router";
import { LineBandChart } from "@/components/charts/lazy";
import ChartBlock from "@/components/views/ChartBlock.vue";
import LatencyLines from "@/components/views/LatencyLines.vue";
import SegmentedSwitch from "@/components/views/SegmentedSwitch.vue";
import {
  LATENCY_LINES,
  LATENCY_METRICS,
  OVERVIEW_LATENCY_METRICS,
  type LatencyData,
  type LatencyLineKey,
  type LatencyMetric,
  type OverviewLatencyMetric,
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
  read: BlockRead<LatencyData>;
  /** Days of the axes before the answer: those of the figures on screen, else of the range asked for. */
  requestedDays: string[];
  height: number;
  testid: string;
  /**
   * For a metric whose signal every turn has: the days with turns (null while unknown), so that the days before
   * its first value read as not measured.
   */
  turnDays?: ReadonlyArray<{ day: string }> | null;
  /** The controls of Overview; `waiting` while there is nothing to draw with them yet. */
  controls?: { to: RouteLocationRaw; waiting: boolean };
}>();
const lines = defineModel<LatencyLineKey[]>("lines", { required: true });
const emit = defineEmits<{ metric: [OverviewLatencyMetric] }>();

const SWITCH = OVERVIEW_LATENCY_METRICS.map((id) => ({
  id,
  label: LATENCY_METRICS[id].title,
}));

const words = computed(() => LATENCY_METRICS[props.metric]);
/** The pressed button: a panel with the switch draws one of its metrics. */
const chosen = computed(
  () => OVERVIEW_LATENCY_METRICS.find((id) => id === props.metric) ?? "turn",
);
const data = computed(() => props.read.data);
const figure = computed(() => data.value?.total.latency);

const state = computed(() => {
  if (props.read.failed) return "failed";
  if (!figure.value) return "pending";
  return figure.value.status === "unavailable" ? "unavailable" : "ready";
});
const days = computed(() =>
  data.value ? daysOf(data.value.window) : props.requestedDays,
);
const labels = computed(() => dayLabels(days.value));

const perDay = computed(() =>
  byDay(days.value, data.value?.days ?? [], (d) => d.latency, undefined),
);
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
  props.turnDays !== undefined && data.value
    ? unmeasuredGap(days.value, props.turnDays, data.value.days)
    : undefined,
);

/** On Overview the load tiles already announce a failed read of turns or model calls, and no other. */
const quiet = computed(
  () =>
    props.controls !== undefined &&
    (props.metric === "turn" || props.metric === "model-call"),
);

/** On the Latency tab each chart says it; Overview says it once, under all its charts. */
const outside = computed(() =>
  props.controls
    ? null
    : outsideNote([data.value?.total.startedOutside ?? 0, words.value.unit]),
);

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
  const title = `${words.value.title} latency per day, ${span}`;
  return value
    ? `${title}: average ${formatDuration(value.avgMs)}, minimum ${formatDuration(value.minMs)}, maximum ${formatDuration(value.maxMs)}, p95 ${formatDuration(value.p95Ms)}, p99 ${formatDuration(value.p99Ms)}`
    : title;
});
</script>

<template>
  <ChartBlock
    :title="controls ? 'Latency' : words.title"
    :state="state"
    :height="height"
    :labels="labels"
    :what="words.what"
    :reason="figure?.status === 'unavailable' ? figure.reason : null"
    :docs-path="figure?.status === 'unavailable' ? figure.docsPath : null"
    :quiet="quiet"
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
        <SegmentedSwitch
          :options="SWITCH"
          :model-value="chosen"
          label="Latency of"
          testid="latency-metric"
          :disabled="controls.waiting"
          class="ml-3.5"
          @update:model-value="emit('metric', $event)"
        />
        <LatencyLines v-model="lines" :disabled="controls.waiting" />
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
    <template #footer><slot /></template>
  </ChartBlock>
</template>
