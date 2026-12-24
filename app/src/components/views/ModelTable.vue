<script setup lang="ts">
/** Latency of the model calls of the range by provider and model, most calls first. */
import { computed } from "vue";
import Panel from "@/components/views/Panel.vue";
import PanelHeader from "@/components/views/PanelHeader.vue";
import Pulse from "@/components/views/Pulse.vue";
import ViewError from "@/components/views/ViewError.vue";
import type { AnalyticsModelCallMetricsBody as CallMetrics } from "@/generated/api/types.gen";
import {
  formatCount,
  formatDuration,
  modelName,
  type BlockRead,
} from "@/lib/overview";

const props = defineProps<{ calls: BlockRead<CallMetrics> }>();

const COLUMNS = [
  { field: "minMs", label: "Min" },
  { field: "avgMs", label: "Average" },
  { field: "maxMs", label: "Max" },
  { field: "p95Ms", label: "p95" },
  { field: "p99Ms", label: "p99" },
] as const;

const rows = computed(() => {
  const models = props.calls.data?.models ?? [];
  return models.map((m) => ({
    key: `${m.provider ?? ""}/${m.model ?? ""}`,
    name: modelName(m, models),
    calls: formatCount(m.calls),
    partial:
      m.latency && m.latency.measured < m.calls
        ? `Latency from ${formatCount(m.latency.measured)} of ${formatCount(m.calls)} calls`
        : undefined,
    cells: COLUMNS.map((c) =>
      m.latency ? formatDuration(m.latency[c.field]) : "—",
    ),
  }));
});
const reason = computed(() => props.calls.data?.total.calls.reason ?? null);
</script>

<template>
  <Panel>
    <template #header><PanelHeader title="By model" /></template>
    <ViewError
      v-if="calls.failed"
      compact
      quiet
      what="the model calls"
      @retry="calls.retry()"
    />
    <ul v-else-if="!calls.data" data-testid="table-placeholder">
      <li
        v-for="width in ['w-1/4', 'w-1/3', 'w-1/5']"
        :key="width"
        class="flex justify-between border-b border-border/60 px-3.5 py-2 text-[13px]"
      >
        <Pulse :class="width" />
        <Pulse class="w-2/5" />
      </li>
    </ul>
    <div
      v-else-if="rows.length === 0"
      class="px-4 py-6 text-center text-sm text-muted-foreground"
      data-testid="latency-models-empty"
    >
      <p>Not measured here.</p>
      <p v-if="reason" class="text-xs">{{ reason }}.</p>
    </div>
    <template v-else>
      <div
        class="overflow-x-auto outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50 focus-visible:ring-inset"
        role="region"
        aria-label="Latency by model"
        tabindex="0"
      >
        <table
          class="w-full min-w-[560px] text-[13px]"
          data-testid="latency-models"
        >
          <thead>
            <tr class="border-b border-border text-muted-foreground">
              <th scope="col" class="px-3.5 py-2 text-left font-medium">
                Model
              </th>
              <th
                v-for="label in ['Calls', ...COLUMNS.map((c) => c.label)]"
                :key="label"
                scope="col"
                class="px-3.5 py-2 text-right font-medium"
              >
                {{ label }}
              </th>
            </tr>
          </thead>
          <tbody>
            <tr
              v-for="r in rows"
              :key="r.key"
              class="border-b border-border/60"
              data-testid="latency-models-row"
            >
              <th scope="row" class="px-3.5 py-1.5 text-left font-normal">
                <code class="text-xs">{{ r.name }}</code>
                <span
                  v-if="r.partial"
                  class="block text-xs whitespace-nowrap text-muted-foreground"
                  data-testid="latency-models-coverage"
                  >{{ r.partial }}</span
                >
              </th>
              <td class="px-3.5 py-1.5 text-right tabular-nums">
                {{ r.calls }}
              </td>
              <td
                v-for="(cell, i) in r.cells"
                :key="i"
                class="px-3.5 py-1.5 text-right whitespace-nowrap tabular-nums"
              >
                {{ cell }}
              </td>
            </tr>
          </tbody>
        </table>
      </div>
      <p
        v-if="calls.data.moreModels > 0"
        class="px-3.5 py-1.5 text-xs text-muted-foreground"
        data-testid="latency-models-more"
      >
        {{ formatCount(calls.data.moreModels) }} more models are not listed.
      </p>
    </template>
  </Panel>
</template>
