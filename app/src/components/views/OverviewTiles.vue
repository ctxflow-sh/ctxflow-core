<script setup lang="ts">
/**
 * The two rows of tiles of Overview: the load of the range (turns, model calls, tokens, turn latency) from the
 * metric reads and the four Health figures.
 */
import { computed } from "vue";
import HealthTiles from "@/components/views/HealthTiles.vue";
import KpiStrip from "@/components/views/KpiStrip.vue";
import KpiTile from "@/components/views/KpiTile.vue";
import type {
  AnalyticsHealthBody as Health,
  AnalyticsModelCallMetricsBody as CallMetrics,
  AnalyticsTurnMetricsBody as TurnMetrics,
} from "@/generated/api/types.gen";
import {
  formatCount,
  formatDuration,
  formatTokens,
  type BlockRead,
} from "@/lib/overview";

const props = defineProps<{
  health: BlockRead<Health>;
  turns: BlockRead<TurnMetrics>;
  calls: BlockRead<CallMetrics>;
  /** `+6.2% vs previous 30 d`; null when there is nothing to compare with. */
  turnsChange: string | null;
  /** The range of the page, kept on every drill-down link. */
  range: { from: string; to: string };
  pathOf: (segment: string) => string;
}>();

interface LoadTile {
  id: string;
  title: string;
  info: string;
  value?: string;
  sub?: string;
  unavailable?: { reason: string | null };
  read: "turns" | "calls";
}

const turnsTiles = computed(() => {
  const total = props.turns.data?.total;
  const latency = total?.latency;
  const covered =
    latency?.status === "partial"
      ? ` · from ${formatCount(latency.value.measured)} of ${formatCount(latency.value.of)} turns`
      : "";
  return {
    turns: {
      id: "turns",
      title: "Turns",
      info: "Agent turns received in the range.",
      read: "turns",
      value: total ? formatCount(total.turns) : undefined,
      sub: props.turnsChange ?? undefined,
    },
    latency: {
      id: "turn-latency",
      title: "Turn latency, average",
      info: "Time from the start of a turn to its end.",
      read: "turns",
      value: latency?.value ? formatDuration(latency.value.avgMs) : undefined,
      sub: latency?.value
        ? `p95 ${formatDuration(latency.value.p95Ms)}${covered}`
        : undefined,
      unavailable:
        latency?.status === "unavailable"
          ? { reason: latency.reason }
          : undefined,
    },
  } satisfies Record<string, LoadTile>;
});

const callTiles = computed(() => {
  const total = props.calls.data?.total;
  const calls = total?.calls;
  const tokens = total?.tokens;
  const turns = props.turns.data?.total.turns ?? 0;
  return {
    calls: {
      id: "model-calls",
      title: "Model calls",
      info: "Calls to a language model; a wrapped call counts once.",
      read: "calls",
      value:
        calls && calls.value !== null ? formatCount(calls.value) : undefined,
      sub:
        calls && calls.value !== null && turns > 0
          ? `${(calls.value / turns).toFixed(1)} per turn`
          : undefined,
      unavailable:
        calls?.status === "unavailable" ? { reason: calls.reason } : undefined,
    },
    tokens: {
      id: "tokens",
      title: "Tokens",
      info: "Input and output tokens of the model calls.",
      read: "calls",
      value: tokens?.value ? formatTokens(tokens.value) : undefined,
      sub:
        tokens?.status === "partial"
          ? `from ${formatCount(tokens.value.measured)} of ${formatCount(tokens.value.of)} calls`
          : undefined,
      unavailable:
        tokens?.status === "unavailable"
          ? { reason: tokens.reason }
          : undefined,
    },
  } satisfies Record<string, LoadTile>;
});

const load = computed((): LoadTile[] => [
  turnsTiles.value.turns,
  callTiles.value.calls,
  callTiles.value.tokens,
  turnsTiles.value.latency,
]);
</script>

<template>
  <div class="flex flex-col">
    <h2 class="sr-only">Load and health</h2>
    <KpiStrip :cols="4" data-testid="load-tiles">
      <KpiTile
        v-for="t in load"
        :key="t.id"
        :title="t.title"
        :info="t.info"
        :value="t.value"
        :sub="t.sub"
        :unavailable="t.unavailable"
        :pending="!(t.read === 'turns' ? turns.data : calls.data)"
        :failed="t.read === 'turns' ? turns.failed : calls.failed"
        :quiet="t.id !== 'turns' && t.id !== 'model-calls'"
        show-reason
        steady
        :testid="`load-${t.id}`"
        @retry="t.read === 'turns' ? turns.retry() : calls.retry()"
      />
    </KpiStrip>
    <HealthTiles :health="health" :range="range" :path-of="pathOf" />
  </div>
</template>
