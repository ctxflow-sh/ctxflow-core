<script setup lang="ts">
/**
 * A share per UTC day as a line of percentages, with the share of the range over it. A day with nothing to divide
 * has no data; a day before the first evaluated one is not measured.
 */
import { computed } from "vue";
import { RouterLink, type RouteLocationRaw } from "vue-router";
import { signalGuidePath } from "#shared/docs";
import { LineBandChart } from "@/components/charts/lazy";
import ChartBlock from "@/components/views/ChartBlock.vue";
import FigureLine from "@/components/views/FigureLine.vue";
import type {
  AnalyticsAppliedWindow as AppliedWindow,
  AnalyticsContextFigureBody as ContextFigure,
  AnalyticsStaleContextFigureBody as StaleFigure,
} from "@/generated/api/types.gen";
import { formatRatio } from "@/lib/format";
import {
  axisMax,
  byDay,
  chartAxis,
  daySpan,
  formatCount,
} from "@/lib/overview";

const props = withDefaults(
  defineProps<{
    title: string;
    /** `stale-context`: the test ids of the chart and of its link start with it. */
    testid: string;
    /** What could not be loaded. */
    what: string;
    /** What the figure counts: "items", "turns" or "calls". */
    unit: string;
    /** Written after the percentage instead of "N of M units". */
    caption?: string;
    /** Undefined until the first answer and after a failed one. */
    data?: {
      window: AppliedWindow;
      figure: ContextFigure | StaleFigure;
    } | null;
    failed: boolean;
    /** Another chart of the same read announces its failure. */
    quiet?: boolean;
    /** A shorter "why" than the one of the figure. */
    why?: { text: string; docsPath: string | null } | null;
    /** Days of the axes before the answer. */
    requestedDays: string[];
    /** Height of the plot, px. */
    height: number;
    /** The list behind the figure. */
    to?: RouteLocationRaw;
  }>(),
  { caption: undefined, data: undefined, why: null, to: undefined },
);
defineEmits<{ retry: [] }>();

const total = computed(() => props.data?.figure.total);
/** The figure when it is the stale context, the only one that can leave items out. */
const stale = computed(() => {
  const figure = props.data?.figure;
  return figure && "evaluatedFrom" in figure ? figure : null;
});
const evaluatedFrom = computed(() => stale.value?.evaluatedFrom ?? null);

/**
 * Why there is nothing to draw. The stale context says one thing whatever the server or Health say, so that it
 * does not change while the page fills.
 */
const unmeasured = computed(() =>
  stale.value
    ? {
        reason: "No retrieved item has a known source state",
        docsPath: signalGuidePath("source-reads"),
      }
    : {
        reason: props.why?.text ?? total.value?.reason,
        docsPath: props.why?.docsPath ?? total.value?.docsPath,
      },
);

/** What the line under the chart says: that days are left out, else why the total is not of every item. */
const note = computed(() => {
  if (evaluatedFrom.value) {
    return {
      testid: "stale-cut-note",
      text: "Counts the newest 20,000 items. Pick a shorter range to see every day",
    };
  }
  const partial =
    stale.value && total.value?.status === "partial"
      ? total.value.reason
      : null;
  return { testid: "stale-partial-note", text: partial };
});

const state = computed(() => {
  if (props.failed) return "failed";
  if (!total.value) return "pending";
  return total.value.value === null ? "unavailable" : "ready";
});

const view = computed(() => {
  const { days, labels } = chartAxis(props.data, props.requestedDays);
  const values = byDay(
    days,
    props.data?.figure.days ?? [],
    (d) =>
      d.denominator > 0 ? (d.numerator / d.denominator) * 100 : undefined,
    undefined,
  );
  const value = total.value?.value ?? null;
  const ratio = formatRatio(value?.ratio ?? null) ?? "—";
  const counts = value
    ? `${formatCount(value.numerator)} of ${formatCount(value.denominator)} ${props.unit}`
    : "";
  const cut = evaluatedFrom.value;
  const unevaluated = cut ? days.filter((day) => day < cut).length : 0;
  return {
    labels,
    values,
    ratio,
    counts,
    max: axisMax(values),
    gap:
      unevaluated > 0
        ? { count: unevaluated, text: "Not measured" }
        : undefined,
    name: `${props.title} per day, ${daySpan(labels)}: ${ratio}, ${counts}`,
  };
});

const percent = (v: number): string => `${Math.round(v * 10) / 10} %`;
</script>

<template>
  <ChartBlock
    :title="title"
    :state="state"
    :height="height"
    :sub-height="40"
    :labels="view.labels"
    :what="what"
    :quiet="quiet"
    :reason="unmeasured.reason"
    :docs-path="unmeasured.docsPath"
    :note="note.text"
    :note-testid="note.testid"
    :data-testid="`${testid}-chart`"
    @retry="$emit('retry')"
  >
    <template v-if="to" #actions>
      <RouterLink
        :to="to"
        class="text-primary underline-offset-2 hover:underline"
        :data-testid="`${testid}-more`"
        >Conversations →</RouterLink
      >
    </template>
    <template #sub>
      <FigureLine :value="view.ratio">{{ caption ?? view.counts }}</FigureLine>
    </template>
    <template #default="plot">
      <LineBandChart
        :name="view.name"
        :labels="view.labels"
        :height="plot.height"
        :max="view.max"
        :format="percent"
        :gap="view.gap"
        :series="[
          {
            key: testid,
            label: title,
            color: 'var(--series-1)',
            width: 2,
            values: view.values,
          },
        ]"
      />
    </template>
  </ChartBlock>
</template>
