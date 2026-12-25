<script setup lang="ts">
/**
 * The daily charts of Pipelines & data: the spans received, their ingest lag and the pipeline runs with the
 * failed ones. A read with two charts announces its failure on one of them.
 */
import { computed } from "vue";
import { RouterLink, type RouteLocationRaw } from "vue-router";
import { LineBandChart, StackedBarChart } from "@/components/charts/lazy";
import ChartBlock from "@/components/views/ChartBlock.vue";
import FigureLine from "@/components/views/FigureLine.vue";
import SeriesLegend from "@/components/views/SeriesLegend.vue";
import type {
  AnalyticsIngestMetricsBody as IngestMetrics,
  AnalyticsPipelineMetricsBody as PipelineMetrics,
} from "@/generated/api/types.gen";
import { plural } from "@/lib/format";
import {
  axisMax,
  byDay,
  chartAxis,
  daySpan,
  durationAxisMax,
  formatCompact,
  formatCount,
  formatDuration,
  formatDurationTick,
  type BlockRead,
} from "@/lib/overview";

const props = defineProps<{
  ingest: BlockRead<IngestMetrics>;
  pipelines: BlockRead<PipelineMetrics>;
  /** Days of the axes before an answer. */
  requestedDays: string[];
  /** The views behind the figures. */
  dataTo: RouteLocationRaw;
  pipelinesTo: RouteLocationRaw;
}>();

const HEIGHT = 120;
/** A figure and, under it, up to two lines. */
const SUB_HEIGHT = 72;

function stateOf(
  read: BlockRead<unknown>,
  figure: { status: string } | undefined,
) {
  if (read.failed) return "failed";
  if (!figure) return "pending";
  return figure.status === "unavailable" ? "unavailable" : "ready";
}

const spans = computed(() => {
  const data = props.ingest.data;
  const { days, labels, length } = chartAxis(data, props.requestedDays);
  const values = byDay(days, data?.days ?? [], (d) => d.spans, 0);
  const total = data?.total.spans.value ?? 0;
  const top = Math.max(0, ...values);
  return {
    labels,
    length,
    total,
    figure: data?.total.spans,
    max: axisMax(values),
    series: [
      { key: "spans", label: "Spans", color: "var(--series-1)", values },
    ],
    name: `Spans received per day, ${daySpan(labels)}: ${formatCount(total)} in total, at most ${formatCount(top)} on ${labels[values.indexOf(top)] ?? ""}`,
  };
});

const lag = computed(() => {
  const data = props.ingest.data;
  const { days, labels } = chartAxis(data, props.requestedDays);
  // A day with spans and no lag is not measured; a day without spans has no value.
  const values = byDay(
    days,
    data?.days ?? [],
    (d) => d.lag?.avgMs ?? null,
    undefined,
  );
  const figure = data?.total.lag;
  const value = figure?.value ?? null;
  const summary = value
    ? `: average ${formatDuration(value.avgMs)}, p95 ${formatDuration(value.p95Ms)}`
    : "";
  return {
    labels,
    figure,
    average: value ? formatDuration(value.avgMs) : "—",
    p95: value ? formatDuration(value.p95Ms) : "—",
    coverage:
      figure?.status === "partial"
        ? `from ${formatCount(figure.value.measured)} of ${formatCount(figure.value.of)} spans`
        : null,
    max: durationAxisMax(values),
    series: [
      {
        key: "lag",
        label: "Average",
        color: "var(--series-1)",
        width: 2,
        values,
      },
    ],
    name: `Average ingest lag per day, ${daySpan(labels)}${summary}`,
  };
});

/** The runs of a day that did not fail: none without runs, not measured when the failed ones are not read. */
function notFailed(d: PipelineMetrics["runs"]["days"][number] | null) {
  if (d === null) return 0;
  return d.failed === null ? null : d.runs - d.failed;
}

/** What the runs chart says when the failed runs of its days up to `last` are not read. */
function unsplitNote(last: number, labels: string[]): string | null {
  if (last < 0) return null;
  const next = labels[last + 1];
  return next === undefined
    ? "Failed runs of these days are not measured"
    : `Failed runs before ${next} are not measured`;
}

/** The failed runs of the range in words; a lower bound when they were not all read. */
function failedOf(
  figure: PipelineMetrics["runs"]["failed"] | undefined,
): string {
  if (!figure?.value) return "";
  const least = figure.status === "partial" ? "at least " : "";
  return `${least}${formatCount(figure.value.numerator)} failed`;
}

const runs = computed(() => {
  const data = props.pipelines.data;
  const { days, labels, length } = chartAxis(data, props.requestedDays);
  const rows = byDay(days, data?.runs.days ?? [], (d) => d, null);
  // A day whose failed runs are not all read shows its runs whole.
  const split = rows.map((d) => d === null || d.failed !== null);
  const lastUnsplit = split.lastIndexOf(false);
  const series = [
    {
      key: "ok",
      label: "Runs",
      color: "var(--series-1)",
      values: rows.map(notFailed),
    },
    {
      key: "failed",
      label: "Failed",
      color: "var(--destructive)",
      values: rows.map((d) => (d === null ? 0 : d.failed)),
    },
  ];
  if (lastUnsplit >= 0) {
    series.push({
      key: "unsplit",
      label: "Not split",
      color: "var(--series-other)",
      values: rows.map((d, i) => (split[i] ? 0 : (d?.runs ?? 0))),
    });
  }
  const total = data?.runs.total.value ?? 0;
  const failedText = failedOf(data?.runs.failed);
  const inName = failedText && `, ${failedText}`;
  return {
    labels,
    length,
    total,
    failedText,
    figure: data?.runs.total,
    note: unsplitNote(lastUnsplit, labels),
    max: axisMax(rows.map((d) => d?.runs ?? 0)),
    series,
    name: `Pipeline runs per day, ${daySpan(labels)}: ${formatCount(total)} in total${inName}`,
  };
});
</script>

<template>
  <div class="grid grid-cols-1 lg:grid-cols-3">
    <ChartBlock
      title="Spans received"
      :state="stateOf(ingest, spans.figure)"
      :height="HEIGHT"
      :sub-height="SUB_HEIGHT"
      :labels="spans.labels"
      what="the spans received"
      :reason="spans.figure?.reason"
      :docs-path="spans.figure?.docsPath"
      class="border-b border-border lg:border-r"
      data-testid="spans-chart"
      @retry="ingest.retry()"
    >
      <template #actions>
        <RouterLink
          :to="dataTo"
          class="text-primary underline-offset-2 hover:underline"
          data-testid="spans-more"
          >Data received →</RouterLink
        >
      </template>
      <template #sub>
        <FigureLine :value="formatCount(spans.total)">
          in {{ plural(spans.length, "day") }}
        </FigureLine>
      </template>
      <StackedBarChart
        :name="spans.name"
        :labels="spans.labels"
        :height="HEIGHT"
        :max="spans.max"
        :format="formatCount"
        :axis-format="formatCompact"
        whole
        :series="spans.series"
      />
    </ChartBlock>

    <ChartBlock
      title="Ingest lag"
      :state="stateOf(ingest, lag.figure)"
      :height="HEIGHT"
      :sub-height="SUB_HEIGHT"
      :labels="lag.labels"
      what="the ingest lag"
      quiet
      :reason="lag.figure?.reason"
      :docs-path="lag.figure?.docsPath"
      class="border-b border-border lg:border-r"
      data-testid="ingest-lag-chart"
      @retry="ingest.retry()"
    >
      <template #sub>
        <FigureLine :value="lag.average">
          average, end of span to received
        </FigureLine>
        <p class="text-xs text-muted-foreground">p95 {{ lag.p95 }}</p>
        <p v-if="lag.coverage" class="truncate text-xs text-muted-foreground">
          {{ lag.coverage }}
        </p>
      </template>
      <LineBandChart
        :name="lag.name"
        :labels="lag.labels"
        :height="HEIGHT"
        :max="lag.max"
        :format="formatDuration"
        :axis-format="formatDurationTick"
        :series="lag.series"
      />
    </ChartBlock>

    <ChartBlock
      title="Pipeline runs"
      :state="stateOf(pipelines, runs.figure)"
      :height="HEIGHT"
      :sub-height="SUB_HEIGHT"
      :labels="runs.labels"
      what="the pipeline runs"
      :reason="runs.figure?.reason"
      :docs-path="runs.figure?.docsPath"
      :note="runs.note"
      note-testid="runs-not-split"
      class="border-b border-border"
      data-testid="runs-chart"
      @retry="pipelines.retry()"
    >
      <template #actions>
        <RouterLink
          :to="pipelinesTo"
          class="text-primary underline-offset-2 hover:underline"
          data-testid="runs-more"
          >Pipelines →</RouterLink
        >
      </template>
      <template #sub>
        <FigureLine :value="formatCount(runs.total)">
          {{ runs.failedText }}
        </FigureLine>
        <SeriesLegend label="Pipeline runs" :series="runs.series" />
      </template>
      <template #default="plot">
        <StackedBarChart
          :name="runs.name"
          :labels="runs.labels"
          :height="plot.height"
          :max="runs.max"
          :format="formatCount"
          :axis-format="formatCompact"
          whole
          :series="runs.series"
        />
      </template>
    </ChartBlock>
  </div>
</template>
