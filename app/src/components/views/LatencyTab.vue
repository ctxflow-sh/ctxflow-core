<script setup lang="ts">
/**
 * The Latency tab: turns, model calls, tool calls and app calls with one set of line buttons, then the models
 * and the tools.
 */
import { computed } from "vue";
import { RouterLink, type RouteLocationRaw } from "vue-router";
import LatencyLines from "@/components/views/LatencyLines.vue";
import LatencyPanel from "@/components/views/LatencyPanel.vue";
import LatencyTable from "@/components/views/LatencyTable.vue";
import type {
  AnalyticsAppCallMetricsBody as AppCallMetrics,
  AnalyticsModelCallMetricsBody as CallMetrics,
  AnalyticsToolCallMetricsBody as ToolCallMetrics,
  AnalyticsTurnMetricsBody as TurnMetrics,
} from "@/generated/api/types.gen";
import type { LatencyLineKey } from "@/lib/latency-lines";
import { modelName, type BlockRead } from "@/lib/overview";

const props = defineProps<{
  turns: BlockRead<TurnMetrics>;
  calls: BlockRead<CallMetrics>;
  tools: BlockRead<ToolCallMetrics>;
  appCalls: BlockRead<AppCallMetrics>;
  /** The App calls page. */
  appCallsTo: RouteLocationRaw;
  requestedDays: string[];
}>();
const lines = defineModel<LatencyLineKey[]>("lines", { required: true });

const charts = computed(
  () =>
    [
      {
        metric: "turn",
        read: props.turns,
        turnDays: undefined,
      },
      {
        metric: "model-call",
        read: props.calls,
        turnDays: props.turns.data?.days ?? null,
      },
      { metric: "tool-call", read: props.tools, turnDays: undefined },
      { metric: "app-call", read: props.appCalls, turnDays: undefined },
    ] as const,
);
/** Nothing answered yet: there is nothing to draw with the line buttons. */
const waiting = computed(() =>
  charts.value.every((c) => !c.read.data && !c.read.failed),
);

const modelRows = computed(() => {
  const models = props.calls.data?.models;
  return (
    models?.map((m) => ({
      key: `${m.provider ?? ""}/${m.model ?? ""}`,
      name: modelName(m, models),
      count: m.calls,
      units: m.calls,
      latency: m.latency,
    })) ?? null
  );
});
const toolRows = computed(
  () =>
    props.tools.data?.tools.map((t) => ({
      key: t.tool,
      name: t.tool,
      count: t.calls,
      units: t.calls,
      latency: t.latency,
    })) ?? null,
);
const toolCalls = computed(() => props.tools.data?.total.calls);
</script>

<template>
  <div class="flex flex-col">
    <LatencyLines
      v-model="lines"
      class="border-b border-border"
      :disabled="waiting"
    />
    <div class="grid grid-cols-1 lg:grid-cols-2">
      <LatencyPanel
        v-for="c in charts"
        :key="c.metric"
        v-model:lines="lines"
        :metric="c.metric"
        :read="c.read"
        :turn-days="c.turnDays"
        :requested-days="requestedDays"
        :height="160"
        :testid="`latency-chart-${c.metric}`"
        class="border-b border-border lg:odd:border-r"
      >
        <p
          v-if="c.metric === 'app-call'"
          class="px-3.5 pt-1 pb-2 text-xs text-muted-foreground"
          data-testid="latency-app-call-note"
        >
          Includes calls made inside turns.
          <RouterLink
            :to="appCallsTo"
            class="text-primary underline underline-offset-2"
            >App calls</RouterLink
          >
          lists only those outside them.
        </p>
      </LatencyPanel>
    </div>
    <p
      class="border-b border-border px-3.5 py-1.5 text-xs text-muted-foreground"
    >
      Days are in UTC.
    </p>
    <div class="@container">
      <!-- Side by side when each table has room for its columns. -->
      <div class="grid grid-cols-1 @min-[68rem]:grid-cols-2">
        <LatencyTable
          title="By model"
          subject="Model"
          plural="models"
          testid="latency-models"
          :rows="modelRows"
          :failed="calls.failed"
          what="the model calls"
          :reason="calls.data?.total.calls.reason"
          :more="calls.data?.moreModels"
          class="border-b border-border @min-[68rem]:border-r"
          @retry="calls.retry()"
        />
        <LatencyTable
          title="By tool"
          subject="Tool"
          plural="tools"
          testid="latency-tools"
          :rows="toolRows"
          :failed="tools.failed"
          what="the tool calls"
          :reason="toolCalls?.reason"
          :docs-path="toolCalls?.docsPath"
          :more="tools.data?.moreTools"
          class="border-b border-border"
          @retry="tools.retry()"
        />
      </div>
    </div>
  </div>
</template>
