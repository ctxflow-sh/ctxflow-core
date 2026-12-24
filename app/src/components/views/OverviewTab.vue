<script setup lang="ts">
/**
 * Overview, the landing view of an environment: the load tiles and the Health tiles, latency next to "Needs
 * attention", the daily charts, the secondary figures of Health and its data side. Each block fills with its
 * own read. A range with no turns keeps only the data side.
 */
import AttentionPlaceholder from "@/components/views/AttentionPlaceholder.vue";
import AttentionRows from "@/components/views/AttentionRows.vue";
import HealthData from "@/components/views/HealthData.vue";
import HealthSecondary from "@/components/views/HealthSecondary.vue";
import LatencyPanel from "@/components/views/LatencyPanel.vue";
import Panel from "@/components/views/Panel.vue";
import PanelHeader from "@/components/views/PanelHeader.vue";
import OverviewCharts from "@/components/views/OverviewCharts.vue";
import OverviewTiles from "@/components/views/OverviewTiles.vue";
import ViewError from "@/components/views/ViewError.vue";
import type { RouteLocationRaw } from "vue-router";
import type {
  AnalyticsHealthBody as Health,
  AnalyticsModelCallMetricsBody as CallMetrics,
  AnalyticsTurnMetricsBody as TurnMetrics,
} from "@/generated/api/types.gen";
import type { KpiLinks } from "@/lib/health-data";
import type { LatencyLineKey, LatencyMetric } from "@/lib/latency-lines";
import { daysOf, type BlockRead } from "@/lib/overview";
import { computed } from "vue";

const props = defineProps<{
  health: BlockRead<Health>;
  turns: BlockRead<TurnMetrics>;
  calls: BlockRead<CallMetrics>;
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
const metric = defineModel<LatencyMetric>("metric", { required: true });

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
          :turns="turns"
          :calls="calls"
          :requested-days="requestedDays"
          :height="196"
          testid="latency-chart"
          :controls="{ to: latencyTo }"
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
            <Panel v-else class="[grid-area:1/1]">
              <template #header>
                <PanelHeader title="Needs attention" />
              </template>
              <ViewError
                compact
                quiet
                what="the health figures"
                @retry="health.retry()"
              />
            </Panel>
          </template>
        </div>
      </div>
      <OverviewCharts
        :turns="turns"
        :calls="calls"
        :health="health"
        :requested-days="requestedDays"
        :health-days="healthDays"
      />
    </template>
    <HealthSecondary
      v-if="!empty && !health.failed"
      :health="health"
      :range="links.range"
      :path-of="links.pathOf"
      :stopped-signals="stoppedSignals"
    />
    <HealthData :health="health" :links="links" />
  </div>
</template>
