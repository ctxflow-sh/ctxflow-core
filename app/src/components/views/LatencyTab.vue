<script setup lang="ts">
/** The Latency tab: turns and model calls side by side with one set of line buttons, and the models. */
import LatencyLines from "@/components/views/LatencyLines.vue";
import LatencyPanel from "@/components/views/LatencyPanel.vue";
import ModelTable from "@/components/views/ModelTable.vue";
import type {
  AnalyticsModelCallMetricsBody as CallMetrics,
  AnalyticsTurnMetricsBody as TurnMetrics,
} from "@/generated/api/types.gen";
import type { LatencyLineKey } from "@/lib/latency-lines";
import type { BlockRead } from "@/lib/overview";

defineProps<{
  turns: BlockRead<TurnMetrics>;
  calls: BlockRead<CallMetrics>;
  requestedDays: string[];
}>();
const lines = defineModel<LatencyLineKey[]>("lines", { required: true });
</script>

<template>
  <div class="flex flex-col">
    <LatencyLines
      v-model="lines"
      class="border-b border-border"
      :disabled="!turns.data && !calls.data && !turns.failed && !calls.failed"
    />
    <div class="grid grid-cols-1 lg:grid-cols-2">
      <LatencyPanel
        v-for="metric in ['turn', 'model-call'] as const"
        :key="metric"
        v-model:lines="lines"
        :metric="metric"
        :turns="turns"
        :calls="calls"
        :requested-days="requestedDays"
        :height="160"
        :testid="`latency-chart-${metric}`"
        class="border-b border-border lg:odd:border-r"
      />
    </div>
    <p
      class="border-b border-border px-3.5 py-1.5 text-xs text-muted-foreground"
    >
      Days are in UTC.
    </p>
    <ModelTable :calls="calls" class="border-b border-border" />
  </div>
</template>
