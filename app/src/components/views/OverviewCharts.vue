<script setup lang="ts">
/** The daily charts of Overview: turns and tokens, each whole or by group, and turns with stale context. */
import { computed } from "vue";
import { LineBandChart, StackedBarChart } from "@/components/charts/lazy";
import ChartBlock from "@/components/views/ChartBlock.vue";
import FigureLine from "@/components/views/FigureLine.vue";
import SegmentedSwitch from "@/components/views/SegmentedSwitch.vue";
import SeriesLegend from "@/components/views/SeriesLegend.vue";
import type {
  AnalyticsHealthBody as Health,
  AnalyticsModelCallMetricsBody as CallMetrics,
  AnalyticsTurnMetricsBody as TurnMetrics,
} from "@/generated/api/types.gen";
import {
  axisMax,
  byDay,
  dayLabels,
  daysOf,
  formatCompact,
  formatCount,
  formatTokens,
  lengthInDays,
  tokenSeries,
  tokenSum,
  turnSeries,
  unmeasuredGap,
  type BlockRead,
  type TokenGroupBy,
  type TurnGroupBy,
} from "@/lib/overview";
import { formatRatio, plural } from "@/lib/format";
import { missingSignal } from "@/lib/missing-signal";

const props = defineProps<{
  turns: BlockRead<TurnMetrics>;
  calls: BlockRead<CallMetrics>;
  callsByAgent: BlockRead<CallMetrics>;
  callsByService: BlockRead<CallMetrics>;
  health: BlockRead<Health>;
  /** Days of the axes before an answer: those of the figures on screen, else of the range asked for. */
  requestedDays: string[];
  /** Window of the answer of Health on screen: it has none of its own. */
  healthDays: string[];
}>();

const turnsBy = defineModel<"total" | TurnGroupBy>("turnsBy", {
  required: true,
});
const tokensBy = defineModel<TokenGroupBy>("tokensBy", { required: true });

const TURN_SWITCH = [
  { id: "total", label: "Total" },
  { id: "agent", label: "Agent" },
  { id: "service", label: "Service" },
] as const;
const TOKEN_SWITCH = [
  { id: "model", label: "Model" },
  { id: "agent", label: "Agent" },
  { id: "service", label: "Service" },
] as const;
const GROUPS = { model: "Models", agent: "Agents", service: "Services" };

const HEIGHT = 120;
/** A figure and, under it, up to two lines of legend. */
const SUB_WITH_LEGEND = 72;

function stateOf(read: { failed: boolean; data: unknown }) {
  if (read.failed) return "failed";
  return read.data ? "ready" : "pending";
}

function span(labels: string[]): string {
  return `${labels[0] ?? ""} to ${labels.at(-1) ?? ""}`;
}

/** The days of a chart: of the window of its answer, else the ones given for it. */
function axisOf(data: TurnMetrics | CallMetrics | null | undefined) {
  const days = data ? daysOf(data.window) : props.requestedDays;
  return {
    days,
    labels: dayLabels(days),
    length: data ? lengthInDays(data.window) : 0,
  };
}

const mostFrom = (label: string | undefined): string =>
  label === undefined ? "" : `, most from ${label}`;

const turnView = computed(() => {
  const data = props.turns.data;
  const by = turnsBy.value;
  const { days, labels, length } = axisOf(data);
  const values = byDay(days, data?.days ?? [], (d) => d.turns, 0);
  const total = data?.total.turns ?? 0;
  const top = Math.max(0, ...values);
  const groups = by === "total" || !data ? [] : turnSeries(data, by, days);
  const grouped = by === "total" ? "" : ` by ${by}`;
  return {
    labels,
    total,
    length,
    max: axisMax(values),
    legend: by === "total" ? null : { label: GROUPS[by], series: groups },
    series:
      by === "total"
        ? [{ key: "turns", label: "Turns", color: "var(--series-1)", values }]
        : groups,
    name: `Turns per day${grouped}, ${span(labels)}: ${formatCount(total)} in total, at most ${formatCount(top)} on ${labels[values.indexOf(top)] ?? ""}${mostFrom(groups[0]?.label)}`,
  };
});

/** The read that has the groups of the tokens chart. */
const tokenRead = computed(
  () =>
    ({
      model: props.calls,
      agent: props.callsByAgent,
      service: props.callsByService,
    })[tokensBy.value],
);

const tokenView = computed(() => {
  const data = tokenRead.value.data;
  const by = tokensBy.value;
  const { days, labels, length } = axisOf(data);
  const series = data ? tokenSeries(data, by, days) : [];
  // The total and its coverage are the same whatever the groups.
  const figure = props.calls.data?.total.tokens;
  const total = tokenSum(figure?.value ?? null);
  const perDay = byDay(days, data?.days ?? [], (d) => tokenSum(d.tokens), 0);
  return {
    labels,
    figure,
    written: formatTokens(figure?.value ?? null),
    series,
    legend: GROUPS[by],
    length,
    max: axisMax(perDay),
    coverage:
      figure?.status === "partial"
        ? `, from ${formatCount(figure.value.measured)} of ${formatCount(figure.value.of)} calls`
        : "",
    gap: data
      ? unmeasuredGap(days, props.turns.data?.days ?? null, data.days)
      : undefined,
    name: `Tokens per day by ${by}, ${span(labels)}: ${total === null ? "—" : formatCount(total)} in total${mostFrom(series[0]?.label)}`,
  };
});

const tokenState = computed(() => {
  if (tokenView.value.figure?.status === "unavailable") return "unavailable";
  if (props.calls.failed || tokenRead.value.failed) return "failed";
  return props.calls.data && tokenRead.value.data ? "ready" : "pending";
});

function retryTokens(): void {
  if (props.calls.failed) props.calls.retry();
  if (tokensBy.value !== "model" && tokenRead.value.failed) {
    tokenRead.value.retry();
  }
}

const freshness = computed(() => props.health.data?.data.freshness);
const staleView = computed(() => {
  const days = props.healthDays;
  const labels = dayLabels(days);
  const trend = freshness.value?.value;
  // The trend lists every day: one without a known item has turns that are not measured, or none. Only the
  // turns of the range can say none; until they are here, or when they failed, it is not measured.
  const turnDays = props.turns.data?.days;
  const turned = new Set(
    turnDays?.filter((d) => d.turns > 0).map((d) => d.day),
  );
  const values = byDay(
    days,
    trend?.byDay ?? [],
    (d) => (d.known > 0 ? (d.stale / d.known) * 100 : null),
    null,
  ).map((v, i) =>
    v === null && turnDays && !turned.has(days[i] ?? "") ? undefined : v,
  );
  const ratio = formatRatio(trend?.turns.ratio ?? null) ?? "—";
  return {
    labels,
    values,
    ratio,
    max: axisMax(values),
    name: `Turns with stale context per day, ${span(labels)}: ${ratio} of turns with a known source state`,
  };
});
const staleWhy = computed(() =>
  props.health.data ? missingSignal(props.health.data, "stale") : null,
);
const staleState = computed(() => {
  const state = stateOf(props.health);
  return state === "ready" &&
    (freshness.value?.status === "unavailable" ||
      freshness.value?.value?.turns.denominator === 0)
    ? "unavailable"
    : state;
});

const percent = (v: number): string => `${Math.round(v * 10) / 10} %`;
</script>

<template>
  <div class="grid grid-cols-1 lg:grid-cols-3">
    <ChartBlock
      title="Turns"
      :state="stateOf(turns)"
      :height="HEIGHT"
      :sub-height="SUB_WITH_LEGEND"
      :labels="turnView.labels"
      what="the turns"
      quiet
      class="border-b border-border lg:border-r"
      data-testid="turns-chart"
      @retry="turns.retry()"
    >
      <template #actions>
        <SegmentedSwitch
          v-model="turnsBy"
          :options="TURN_SWITCH"
          label="Turns by"
          testid="turns-by"
        />
      </template>
      <template #sub>
        <FigureLine :value="formatCount(turnView.total)">
          in {{ plural(turnView.length, "day") }}
        </FigureLine>
        <SeriesLegend v-if="turnView.legend" v-bind="turnView.legend" />
      </template>
      <StackedBarChart
        :key="turnsBy"
        :name="turnView.name"
        :labels="turnView.labels"
        :height="HEIGHT"
        :max="turnView.max"
        :format="formatCount"
        :axis-format="formatCompact"
        whole
        :series="turnView.series"
      />
    </ChartBlock>

    <ChartBlock
      title="Tokens"
      :state="tokenState"
      :height="HEIGHT"
      :sub-height="SUB_WITH_LEGEND"
      :labels="tokenView.labels"
      what="the model calls"
      :quiet="tokensBy === 'model' || calls.failed"
      :reason="tokenView.figure?.reason"
      class="border-b border-border lg:border-r"
      data-testid="tokens-chart"
      @retry="retryTokens"
    >
      <template #actions>
        <SegmentedSwitch
          v-model="tokensBy"
          :options="TOKEN_SWITCH"
          label="Tokens by"
          testid="tokens-by"
        />
      </template>
      <template #sub>
        <FigureLine :value="tokenView.written">
          in {{ plural(tokenView.length, "day") }}{{ tokenView.coverage }}
        </FigureLine>
        <SeriesLegend :label="tokenView.legend" :series="tokenView.series" />
      </template>
      <StackedBarChart
        :key="tokensBy"
        :name="tokenView.name"
        :labels="tokenView.labels"
        :height="HEIGHT"
        :max="tokenView.max"
        :format="formatCount"
        :axis-format="formatCompact"
        whole
        :gap="tokenView.gap"
        :series="tokenView.series"
      />
    </ChartBlock>

    <ChartBlock
      title="Stale context"
      :state="staleState"
      :height="HEIGHT"
      :sub-height="40"
      :labels="staleView.labels"
      what="the health figures"
      quiet
      :reason="staleWhy?.text ?? freshness?.reason"
      :docs-path="staleWhy?.docsPath"
      class="border-b border-border"
      data-testid="stale-context-chart"
      @retry="health.retry()"
    >
      <template #sub>
        <FigureLine :value="staleView.ratio">
          of turns with a known source state
        </FigureLine>
      </template>
      <LineBandChart
        :name="staleView.name"
        :labels="staleView.labels"
        :height="HEIGHT"
        :max="staleView.max"
        :format="percent"
        :series="[
          {
            key: 'stale',
            label: 'Stale turns',
            color: 'var(--series-1)',
            width: 2,
            values: staleView.values,
          },
        ]"
      />
    </ChartBlock>
  </div>
</template>
