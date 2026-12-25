<script setup lang="ts">
/** The daily charts of Overview: turns and tokens, each whole or by group, and stale context. */
import { computed } from "vue";
import { StackedBarChart } from "@/components/charts/lazy";
import ChartBlock from "@/components/views/ChartBlock.vue";
import FigureLine from "@/components/views/FigureLine.vue";
import RatioChart from "@/components/views/RatioChart.vue";
import SegmentedSwitch from "@/components/views/SegmentedSwitch.vue";
import SeriesLegend from "@/components/views/SeriesLegend.vue";
import type {
  AnalyticsHealthBody as Health,
  AnalyticsModelCallMetricsBody as CallMetrics,
  AnalyticsStaleContextMetricsBody as StaleMetrics,
  AnalyticsTurnMetricsBody as TurnMetrics,
} from "@/generated/api/types.gen";
import {
  axisMax,
  byDay,
  chartAxis,
  daySpan,
  formatCompact,
  formatCount,
  formatTokens,
  tokenSeries,
  tokenSum,
  turnSeries,
  unmeasuredGap,
  type BlockRead,
  type TokenGroupBy,
  type TurnGroupBy,
} from "@/lib/overview";
import { plural } from "@/lib/format";
import { missingSignal } from "@/lib/missing-signal";

const props = defineProps<{
  turns: BlockRead<TurnMetrics>;
  calls: BlockRead<CallMetrics>;
  callsByAgent: BlockRead<CallMetrics>;
  callsByService: BlockRead<CallMetrics>;
  stale: BlockRead<StaleMetrics>;
  /** Only for the short "why" of a stale context that is not measured. */
  health: BlockRead<Health>;
  /** Days of the axes before an answer: those of the figures on screen, else of the range asked for. */
  requestedDays: string[];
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

const mostFrom = (label: string | undefined): string =>
  label === undefined ? "" : `, most from ${label}`;

const turnView = computed(() => {
  const data = props.turns.data;
  const by = turnsBy.value;
  const { days, labels, length } = chartAxis(data, props.requestedDays);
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
    name: `Turns per day${grouped}, ${daySpan(labels)}: ${formatCount(total)} in total, at most ${formatCount(top)} on ${labels[values.indexOf(top)] ?? ""}${mostFrom(groups[0]?.label)}`,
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
  const { days, labels, length } = chartAxis(data, props.requestedDays);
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
    name: `Tokens per day by ${by}, ${daySpan(labels)}: ${total === null ? "—" : formatCount(total)} in total${mostFrom(series[0]?.label)}`,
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

const staleWhy = computed(() =>
  props.health.data ? missingSignal(props.health.data, "stale") : null,
);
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

    <RatioChart
      title="Stale context"
      testid="stale-context"
      what="the stale context"
      unit="items"
      caption="of items with a known source state"
      :data="
        stale.data && { window: stale.data.window, figure: stale.data.stale }
      "
      :failed="stale.failed"
      :why="staleWhy"
      :requested-days="requestedDays"
      :height="HEIGHT"
      class="border-b border-border"
      @retry="stale.retry()"
    />
  </div>
</template>
