<script setup lang="ts">
/**
 * The Pipelines & data tab: the daily charts of what was received and run, the data side of Health and the
 * steps of the pipelines.
 */
import { computed } from "vue";
import DataCharts from "@/components/views/DataCharts.vue";
import HealthData from "@/components/views/HealthData.vue";
import LatencyTable from "@/components/views/LatencyTable.vue";
import type {
  AnalyticsHealthBody as Health,
  AnalyticsIngestMetricsBody as IngestMetrics,
  AnalyticsPipelineMetricsBody as PipelineMetrics,
} from "@/generated/api/types.gen";
import type { KpiLinks } from "@/lib/health-data";
import { outsideNote, type BlockRead } from "@/lib/overview";
import { formatCount } from "@/lib/format";

const props = defineProps<{
  health: BlockRead<Health>;
  ingest: BlockRead<IngestMetrics>;
  pipelines: BlockRead<PipelineMetrics>;
  links: KpiLinks;
  stoppedSignals: number;
  requestedDays: string[];
}>();

const to = (segment: string) => ({
  path: props.links.pathOf(segment),
  query: props.links.range,
});

const outside = computed(() =>
  outsideNote([props.pipelines.data?.runs.startedOutside ?? 0, "run"]),
);
const steps = computed(() => props.pipelines.data?.steps);
const stepRows = computed(() => {
  const figure = steps.value;
  if (!figure) return null;
  return (figure.value ?? []).map((s) => ({
    key: JSON.stringify([s.pipeline, s.step]),
    name: `${s.pipeline ?? "Unnamed pipeline"} / ${s.step}`,
    count: s.runs,
    units: s.executions,
    latency: s.latency,
    note:
      s.executions > s.runs
        ? {
            id: "executions",
            text: `${formatCount(s.executions)} executions`,
          }
        : undefined,
  }));
});
</script>

<template>
  <div class="flex flex-col">
    <DataCharts
      :ingest="ingest"
      :pipelines="pipelines"
      :requested-days="requestedDays"
      :data-to="links.pathOf('data-received')"
      :pipelines-to="to('pipelines')"
    />
    <!-- Room for two lines under `xl`: what the answer adds must not move what follows. -->
    <p
      class="min-h-[45px] border-b border-border px-3.5 py-1.5 text-xs text-muted-foreground xl:min-h-0"
    >
      Days are in UTC.
      <span v-if="outside" data-testid="started-outside">{{ outside }}.</span>
    </p>
    <HealthData
      :health="health"
      :links="links"
      :stopped-signals="stoppedSignals"
    />
    <LatencyTable
      title="By step"
      subject="Pipeline / step"
      count-label="Runs"
      unit="executions"
      plural="steps"
      testid="steps"
      table-testid="steps-table"
      :rows="stepRows"
      :failed="pipelines.failed"
      what="the pipeline steps"
      :reason="steps?.reason"
      :docs-path="steps?.docsPath"
      :more="pipelines.data?.moreSteps"
      class="border-b border-border"
      @retry="pipelines.retry()"
    />
  </div>
</template>
