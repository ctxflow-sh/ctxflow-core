<script setup lang="ts">
/**
 * Overview, the landing view of an environment: the load tiles and the Health tiles, latency next to "Needs
 * attention", the daily charts, the secondary figures of Health and its context freshness. Each block fills
 * with its own read. A range with no turns keeps only the freshness.
 */
import AttentionPlaceholder from "@/components/views/AttentionPlaceholder.vue";
import AttentionRows from "@/components/views/AttentionRows.vue";
import FailedPanel from "@/components/views/FailedPanel.vue";
import HealthData from "@/components/views/HealthData.vue";
import HealthSecondary from "@/components/views/HealthSecondary.vue";
import LatencyPanel from "@/components/views/LatencyPanel.vue";
import OverviewCharts from "@/components/views/OverviewCharts.vue";
import OverviewTiles from "@/components/views/OverviewTiles.vue";
import type { RouteLocationRaw } from "vue-router";
import type {
  AnalyticsHealthBody as Health,
  AnalyticsModelCallMetricsBody as CallMetrics,
  AnalyticsToolCallMetricsBody as ToolCallMetrics,
  AnalyticsTurnMetricsBody as TurnMetrics,
} from "@/generated/api/types.gen";
import type { KpiLinks } from "@/lib/health-data";
import {
  LATENCY_METRICS,
  type LatencyLineKey,
  type OverviewLatencyMetric,
} from "@/lib/latency-lines";
import {
  daysOf,
  outsideNote,
  type BlockRead,
  type TokenGroupBy,
  type TurnGroupBy,
} from "@/lib/overview";
import { computed } from "vue";

const props = defineProps<{
  health: BlockRead<Health>;
  turns: BlockRead<TurnMetrics>;
  calls: BlockRead<CallMetrics>;
  /** The model calls grouped by agent and by service, asked for when the tokens chart shows them. */
  callsByAgent: BlockRead<CallMetrics>;
  callsByService: BlockRead<CallMetrics>;
  /** Asked for when the latency chart shows the tool calls. */
  tools: BlockRead<ToolCallMetrics>;
  turnsChange: string | null;
  links: KpiLinks;
  stoppedSignals: number;
  requestedDays: string[];
  /** The range holds no turn: the figures of the turns leave their place to a notice of the page. */
  empty: boolean;
  /** The Latency tab. */
  latencyTo: RouteLocationRaw;
}>();
const lines = defineModel<LatencyLineKey[]>("lines", { required: true });
const metric = defineModel<OverviewLatencyMetric>("metric", { required: true });
const turnsBy = defineModel<"total" | TurnGroupBy>("turnsBy", {
  required: true,
});
const tokensBy = defineModel<TokenGroupBy>("tokensBy", { required: true });

const latencyRead = computed(
  () =>
    ({
      turn: props.turns,
      "model-call": props.calls,
      "tool-call": props.tools,
    })[metric.value],
);
/** Nothing answered yet: there is nothing to draw with the latency controls. */
const waiting = computed(
  () =>
    !props.turns.data &&
    !props.calls.data &&
    !props.turns.failed &&
    !props.calls.failed,
);

const outside = computed(() =>
  outsideNote(
    [props.turns.data?.total.startedOutside ?? 0, LATENCY_METRICS.turn.unit],
    [
      props.calls.data?.total.startedOutside ?? 0,
      LATENCY_METRICS["model-call"].unit,
    ],
    // Only while a chart draws them.
    [
      metric.value === "tool-call"
        ? (props.tools.data?.total.startedOutside ?? 0)
        : 0,
      LATENCY_METRICS["tool-call"].unit,
    ],
  ),
);

const healthDays = computed(() =>
  props.health.data ? daysOf(props.health.data.range) : props.requestedDays,
);
</script>

<template>
  <div class="flex flex-col">
    <template v-if="!empty">
      <OverviewTiles
        :health="health"
        :turns="turns"
        :calls="calls"
        :turns-change="turnsChange"
        :range="links.range"
        :path-of="links.pathOf"
      />
      <div class="grid grid-cols-1 lg:grid-cols-3">
        <LatencyPanel
          v-model:lines="lines"
          :metric="metric"
          :read="latencyRead"
          :turn-days="
            metric === 'model-call' ? (turns.data?.days ?? null) : undefined
          "
          :requested-days="requestedDays"
          :height="196"
          testid="latency-chart"
          :controls="{ to: latencyTo, waiting }"
          class="border-b border-border lg:col-span-2 lg:border-r"
          @metric="metric = $event"
        />
        <!-- Below `lg` the list sits over the charts: the unseen placeholder keeps its height, so nothing
             under it moves when Health answers with fewer rows, none or a failure. -->
        <div class="grid grid-cols-1 border-b border-border">
          <AttentionPlaceholder
            v-if="!health.data && !health.failed"
            class="[grid-area:1/1]"
          />
          <template v-else>
            <AttentionPlaceholder
              ghost
              class="invisible [grid-area:1/1] lg:hidden"
              aria-hidden="true"
            />
            <AttentionRows
              v-if="health.data"
              :items="health.data.attention"
              :more="health.data.moreAttention"
              :path-of="links.pathOf"
              :range="links.range"
              class="[grid-area:1/1]"
            />
            <FailedPanel
              v-else
              title="Needs attention"
              class="[grid-area:1/1]"
              @retry="health.retry()"
            />
          </template>
        </div>
      </div>
      <OverviewCharts
        v-model:turns-by="turnsBy"
        v-model:tokens-by="tokensBy"
        :turns="turns"
        :calls="calls"
        :calls-by-agent="callsByAgent"
        :calls-by-service="callsByService"
        :health="health"
        :requested-days="requestedDays"
        :health-days="healthDays"
      />
      <!-- Room for two lines under `lg`: what the answers add must not move what follows. -->
      <p
        class="min-h-[45px] border-b border-border px-3.5 py-1.5 text-xs text-muted-foreground lg:min-h-0"
        data-testid="chart-days-note"
      >
        Days are in UTC.
        <span v-if="outside" data-testid="started-outside">{{ outside }}.</span>
      </p>
    </template>
    <HealthSecondary
      v-if="!empty && !health.failed"
      :health="health"
      :range="links.range"
      :path-of="links.pathOf"
    />
    <HealthData
      tab="overview"
      :health="health"
      :links="links"
      :stopped-signals="stoppedSignals"
    />
  </div>
</template>
