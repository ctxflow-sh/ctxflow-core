<script setup lang="ts">
/**
 * The value of a condition over time against its threshold, with the range and the period to pick. The line breaks
 * where a period has no value; the rule fires in the red band; the episodes are outlined.
 */
import { computed, useId } from "vue";
import { LineBandChart } from "@/components/charts/lazy";
import type { ChartSpan } from "@/components/charts/types";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import SegmentedSwitch from "@/components/views/SegmentedSwitch.vue";
import type { ConditionPreview } from "@/composables/useConditionPreview";
import type {
  AlertsEpisodeBody as Episode,
  AlertsMetricBody as Metric,
} from "@/generated/api/types.gen";
import {
  RANGES,
  formatValue,
  isSampled,
  measureName,
  sampleNoun,
  type Comparator,
  type SeriesRange,
} from "@/lib/alerts";
import { formatCompact } from "@/lib/overview";

const props = defineProps<{
  preview: ConditionPreview;
  metric: Metric;
  stat: string;
  comparator: Comparator;
  threshold: number;
  minSamples: number;
  /** Episodes of the rule, marked on the range. */
  episodes?: Episode[];
  /** Prefix of the test ids: `<prefix>-range`, `-period`. */
  testid: string;
  /** `data-testid` of the figure. */
  chartTestid: string;
}>();

const periodId = useId();
const range = computed({
  get: () => props.preview.range.value,
  set: (value: SeriesRange) => props.preview.chooseRange(value),
});
const period = computed({
  get: () => String(props.preview.period.value),
  set: (value: string) => {
    const match = props.preview.periods.value.find(
      (p) => String(p.seconds) === value,
    );
    if (match) props.preview.choosePeriod(match.seconds);
  },
});
const periodLabel = computed(
  () =>
    props.preview.periods.value.find(
      (p) => p.seconds === props.preview.period.value,
    )?.label ?? "",
);
const rangeLabel = computed(
  () => RANGES.find((r) => r.id === range.value)?.label ?? "",
);

const format = (value: number): string =>
  formatValue(value, { unit: props.metric.unit, stat: props.stat });
/** A count on the axis is compact and without its unit, which the caption names: long ones do not fit. */
const axisValue = (value: number): string =>
  ["ms", "minutes", ""].includes(props.metric.unit) || props.stat === "ratio"
    ? format(value)
    : formatCompact(value);

const points = computed(() => props.preview.data.value?.series ?? []);

const timeFormat = computed(
  () =>
    new Intl.DateTimeFormat("en-GB", {
      ...(range.value === "7d" ? { day: "numeric", month: "short" } : {}),
      hour: "2-digit",
      minute: "2-digit",
    }),
);
const labels = computed(() =>
  points.value.map((p) => timeFormat.value.format(new Date(p.at))),
);

const max = computed(() => {
  const values = points.value.flatMap((p) =>
    p.value === null ? [] : [p.value],
  );
  return Math.max(...values, props.threshold, 0) * 1.2 || 1;
});

const series = computed(() => [
  {
    key: "value",
    label: measureName(props.metric, props.stat),
    color: "var(--primary)",
    width: 2,
    values: points.value.map((p) => p.value),
  },
  {
    key: "threshold",
    label: "Threshold",
    color: "var(--destructive)",
    width: 1,
    dash: [4, 4],
    values: points.value.map(() => props.threshold),
  },
]);

/** The side of the threshold the rule fires on. */
const band = computed(() => {
  const above = props.comparator.startsWith(">");
  return {
    lower: points.value.map(() => (above ? props.threshold : 0)),
    upper: points.value.map(() => (above ? max.value : props.threshold)),
    color: "var(--destructive)",
  };
});

const sampled = computed(() => isSampled(props.stat));

/** The runs of periods with no value. */
const gaps = computed((): ChartSpan[] => {
  const count = points.value.length;
  if (count < 2) return [];
  const at = (i: number) => Math.min(1, Math.max(0, i / (count - 1)));
  const out: ChartSpan[] = [];
  let from = -1;
  for (let i = 0; i <= count; i++) {
    const empty = i < count && points.value[i]?.value === null;
    if (empty && from < 0) from = i;
    if (!empty && from >= 0) {
      const span = { from: at(from - 0.5), to: at(i - 0.5) };
      out.push({
        ...span,
        tone: "gap",
        ...(sampled.value && span.to - span.from > 0.14
          ? {
              label: `under ${props.minSamples} ${sampleNoun(props.metric, props.minSamples)}`,
            }
          : {}),
      });
      from = -1;
    }
  }
  return out;
});

/** The episodes that overlap the range, as stretches of the plot. */
const marks = computed((): ChartSpan[] => {
  const first = points.value[0];
  const last = points.value.at(-1);
  if (!first || !last) return [];
  const start = Date.parse(first.at);
  const end = Date.parse(last.at);
  if (end <= start) return [];
  const at = (ms: number) =>
    Math.min(1, Math.max(0, (ms - start) / (end - start)));
  return (props.episodes ?? []).flatMap((e): ChartSpan[] => {
    const from = Date.parse(e.startedAt);
    const to = e.endedAt === null ? end : Date.parse(e.endedAt);
    return to < start ? [] : [{ from: at(from), to: at(to), tone: "episode" }];
  });
});

const name = computed(
  () =>
    `${measureName(props.metric, props.stat)} over the last ${rangeLabel.value} against the threshold ${format(props.threshold)}`,
);

const caption = computed(() => {
  const parts = [
    `Last ${rangeLabel.value}: each point is ${measureName(props.metric, props.stat).toLowerCase()} over one ${periodLabel.value} period, ${points.value.length} points.`,
  ];
  if (sampled.value)
    parts.push(
      `A period with fewer than ${props.minSamples} ${sampleNoun(props.metric, props.minSamples)} has no point, so the line breaks there.`,
    );
  parts.push("The rule fires in the red band.");
  if (props.episodes?.length)
    parts.push("Outlined red bands are the episodes, listed below.");
  return parts.join(" ");
});
</script>

<template>
  <div class="flex flex-col gap-2.5">
    <div class="flex flex-wrap items-center gap-x-4 gap-y-2">
      <div
        class="flex items-center gap-2"
        :data-testid="`${testid}-range`"
        :data-value="range"
      >
        <span class="text-xs text-muted-foreground">Range</span>
        <SegmentedSwitch
          v-model="range"
          :options="RANGES"
          label="Range"
          :testid="`${testid}-range`"
        />
      </div>
      <div class="flex items-center gap-2">
        <label :for="periodId" class="text-xs text-muted-foreground"
          >Period</label
        >
        <Select v-model="period">
          <SelectTrigger
            :id="periodId"
            size="sm"
            class="w-28 text-[13px]"
            :data-testid="`${testid}-period`"
            :data-value="period"
          >
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem
              v-for="p in preview.periods.value"
              :key="p.seconds"
              :value="String(p.seconds)"
              >{{ p.label }}</SelectItem
            >
          </SelectContent>
        </Select>
      </div>
    </div>
    <figure
      v-if="points.length > 0"
      class="flex flex-col gap-1"
      :data-testid="chartTestid"
    >
      <LineBandChart
        :name="name"
        :labels="labels"
        :height="160"
        :max="max"
        :format="axisValue"
        :series="series"
        :band="band"
        :spans="[...gaps, ...marks]"
        point-name="Time"
        testid-prefix="alert-chart"
      />
      <p class="text-right font-mono text-[11px] text-destructive">
        threshold {{ format(threshold) }}
      </p>
      <figcaption class="text-xs leading-relaxed text-muted-foreground">
        {{ caption }}
      </figcaption>
    </figure>
  </div>
</template>
