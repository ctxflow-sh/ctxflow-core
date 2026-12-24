<script setup lang="ts">
/** The daily charts of Overview: turns, tokens by model and turns with stale context. */
import { computed } from "vue";
import { LineBandChart, StackedBarChart } from "@/components/charts/lazy";
import ChartBlock from "@/components/views/ChartBlock.vue";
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
  lengthInDays,
  tokenSeries,
  tokenSum,
  unmeasuredLead,
  type BlockRead,
} from "@/lib/overview";
import { formatRatio, plural } from "@/lib/format";

const props = defineProps<{
  turns: BlockRead<TurnMetrics>;
  calls: BlockRead<CallMetrics>;
  health: BlockRead<Health>;
  /** Days of the range asked for, shown before the answers. */
  requestedDays: string[];
  /** Window of the answer of Health on screen: it has none of its own. */
  healthDays: string[];
}>();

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

const turnView = computed(() => {
  const data = props.turns.data;
  const days = data ? daysOf(data.window) : props.requestedDays;
  const labels = dayLabels(days);
  const values = byDay(days, data?.days ?? [], (d) => d.turns, undefined);
  const total = data?.total.turns ?? 0;
  const top = Math.max(0, ...values.filter((v) => v !== undefined));
  return {
    labels,
    values,
    total,
    length: data ? lengthInDays(data.window) : 0,
    max: axisMax(values),
    name: `Turns per day, ${span(labels)}: ${formatCount(total)} in total, at most ${formatCount(top)} on ${labels[values.indexOf(top)] ?? ""}`,
  };
});

const tokenView = computed(() => {
  const data = props.calls.data;
  const days = data ? daysOf(data.window) : props.requestedDays;
  const labels = dayLabels(days);
  const series = data ? tokenSeries(data, days) : [];
  const figure = data?.total.tokens;
  const total = tokenSum(figure?.value ?? null);
  const written = total === null ? "—" : formatCompact(total);
  const perDay = byDay(
    days,
    data?.days ?? [],
    (d) => tokenSum(d.tokens),
    undefined,
  );
  const count = data
    ? unmeasuredLead(days, props.turns.data?.days ?? null, data.days)
    : 0;
  return {
    labels,
    figure,
    written,
    series: series.map((s) => ({
      ...s,
      color:
        s.rank === null ? "var(--series-other)" : `var(--series-${s.rank + 1})`,
    })),
    length: data ? lengthInDays(data.window) : 0,
    max: axisMax(perDay),
    coverage:
      figure?.status === "partial"
        ? `, from ${formatCount(figure.value.measured)} of ${formatCount(figure.value.of)} calls`
        : "",
    gap:
      count > 0
        ? { count, text: `Not measured before ${labels[count] ?? ""}` }
        : undefined,
    name: `Tokens per day by model, ${span(labels)}: ${total === null ? "—" : formatCount(total)} in total${mostFrom(series[0]?.label)}`,
  };
});

const mostFrom = (label: string | undefined): string =>
  label === undefined ? "" : `, most from ${label}`;

const tokenState = computed(() => {
  const state = stateOf(props.calls);
  return state === "ready" && tokenView.value.figure?.status === "unavailable"
    ? "unavailable"
    : state;
});

const freshness = computed(() => props.health.data?.data.freshness);
const staleView = computed(() => {
  const days = props.healthDays;
  const labels = dayLabels(days);
  const trend = freshness.value?.value;
  const values = byDay(
    days,
    trend?.byDay ?? [],
    (d) => (d.known > 0 ? (d.stale / d.known) * 100 : null),
    undefined,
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
const staleState = computed(() => {
  const state = stateOf(props.health);
  return state === "ready" &&
    (freshness.value?.status === "unavailable" ||
      freshness.value?.value?.turns.denominator === 0)
    ? "unavailable"
    : state;
});

const percent = (v: number): string => `${Math.round(v * 10) / 10}%`;
</script>

<template>
  <div class="grid grid-cols-1 lg:grid-cols-3">
    <ChartBlock
      title="Turns"
      :state="stateOf(turns)"
      :height="HEIGHT"
      :sub-height="40"
      :labels="turnView.labels"
      what="the turns"
      quiet
      class="border-b border-border lg:border-r"
      data-testid="turns-chart"
      @retry="turns.retry()"
    >
      <template #sub>
        <p class="truncate text-xs text-muted-foreground">
          <strong class="mr-1.5 text-lg font-semibold text-foreground">{{
            formatCount(turnView.total)
          }}</strong>in {{ plural(turnView.length, "day") }}
        </p>
      </template>
      <StackedBarChart
        :name="turnView.name"
        :labels="turnView.labels"
        :height="HEIGHT"
        :max="turnView.max"
        :format="formatCount"
        :axis-format="formatCompact"
        whole
        :series="[
          {
            key: 'turns',
            label: 'Turns',
            color: 'var(--series-1)',
            values: turnView.values,
          },
        ]"
      />
    </ChartBlock>

    <ChartBlock
      title="Tokens by model"
      :state="tokenState"
      :height="HEIGHT"
      :sub-height="SUB_WITH_LEGEND"
      :labels="tokenView.labels"
      what="the model calls"
      quiet
      :reason="tokenView.figure?.reason"
      class="border-b border-border lg:border-r"
      data-testid="tokens-by-model-chart"
      @retry="calls.retry()"
    >
      <template #sub>
        <p class="truncate text-xs text-muted-foreground">
          <strong class="mr-1.5 text-lg font-semibold text-foreground">{{
            tokenView.written
          }}</strong>in {{ plural(tokenView.length, "day")
          }}{{ tokenView.coverage }}
        </p>
        <ul class="grid grid-cols-2 gap-x-3 text-xs" aria-label="Models">
          <li
            v-for="s in tokenView.series"
            :key="s.key"
            class="flex min-w-0 items-center gap-1.5"
          >
            <span
              class="h-0.5 w-3 shrink-0"
              :style="{ background: s.color }"
              aria-hidden="true"
            />
            <span class="truncate" :title="s.label">{{ s.label }}</span>
          </li>
        </ul>
      </template>
      <StackedBarChart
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
      :reason="freshness?.reason"
      class="border-b border-border"
      data-testid="stale-context-chart"
      @retry="health.retry()"
    >
      <template #sub>
        <p class="truncate text-xs text-muted-foreground">
          <strong class="mr-1.5 text-lg font-semibold text-foreground">{{
            staleView.ratio
          }}</strong>of turns with a known source state
        </p>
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
