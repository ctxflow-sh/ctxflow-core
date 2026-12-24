<script setup lang="ts">
/**
 * The two rows of tiles of Overview: the load of the range (turns, model calls, tokens, turn latency) from the
 * metric reads and the four Health figures in state colour with their drill-down.
 */
import { computed } from "vue";
import type { RouteLocationRaw } from "vue-router";
import DocLinkedText from "@/components/views/DocLinkedText.vue";
import KpiStrip from "@/components/views/KpiStrip.vue";
import KpiTile from "@/components/views/KpiTile.vue";
import {
  HEALTH_FIGURE_LABEL,
  HEALTH_TILES,
  type HealthTileId,
} from "#shared/health";
import type {
  AnalyticsHealthBody as Health,
  AnalyticsModelCallMetricsBody as CallMetrics,
  AnalyticsRatio as Ratio,
  AnalyticsTurnMetricsBody as TurnMetrics,
} from "@/generated/api/types.gen";
import type { Figure } from "@/lib/figure";
import { formatRatio } from "@/lib/format";
import { ISSUES } from "@/lib/issues";
import { missingSignal } from "@/lib/missing-signal";
import {
  formatCount,
  formatDuration,
  formatTokens,
  type BlockRead,
} from "@/lib/overview";
import type { StateTone } from "@/lib/state-tone";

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

interface TileSpec {
  unit: string;
  /** Tone when the count is above 0 (0 is green). */
  tone: Exclude<StateTone, "ok" | "neutral">;
  to: RouteLocationRaw;
  info: string;
}

const conversations = (issue: string): RouteLocationRaw => ({
  path: props.pathOf("conversations"),
  query: { ...props.range, issue },
});

const TILE: Record<HealthTileId, TileSpec> = {
  stale: {
    unit: "items with a known source state",
    tone: "attention",
    to: conversations("stale"),
    info: ISSUES.stale.info,
  },
  "missing-retrieval": {
    unit: "turns",
    tone: "attention",
    to: conversations("missing-retrieval"),
    info: ISSUES["missing-retrieval"].info,
  },
  "never-retrieved": {
    unit: "chunks",
    tone: "attention",
    to: {
      path: props.pathOf("documents"),
      query: { ...props.range, tab: "never-retrieved" },
    },
    info: "Chunks in the index that no agent retrieved in the range.",
  },
  "failed-tools": {
    unit: "calls",
    tone: "failed",
    to: conversations("failed-tool"),
    info: ISSUES["failed-tool"].info,
  },
};

const tiles = computed(() => {
  const h = props.health.data;
  return HEALTH_TILES.map((id) => {
    const spec = TILE[id];
    const f: Figure<Ratio> | undefined = h?.tiles[id];
    const why = h ? missingSignal(h, id) : null;
    if (!f || f.value === null)
      return {
        id,
        spec,
        f,
        why,
        value: undefined,
        tone: "neutral" as const,
        sub: undefined,
        ratio: 0,
        to: undefined,
      };
    const zero = f.value.numerator === 0;
    return {
      id,
      spec,
      f,
      why,
      value: formatRatio(f.value.ratio) ?? "—",
      tone: zero ? ("ok" as const) : spec.tone,
      sub: `${f.value.numerator} of ${f.value.denominator} ${spec.unit}`,
      ratio: f.value.ratio,
      to: zero ? undefined : spec.to,
    };
  });
});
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
    <KpiStrip :cols="4" data-testid="health-tiles">
      <KpiTile
        v-for="(t, i) in tiles"
        :key="t.id"
        :title="HEALTH_FIGURE_LABEL[t.id]"
        :value="t.value"
        :tone="t.tone"
        :sub="t.sub"
        :to="t.to"
        :ratio="t.ratio"
        :unavailable="
          t.f?.status === 'unavailable'
            ? { reason: t.why?.text ?? t.f.reason }
            : undefined
        "
        :docs-path="t.why?.docsPath"
        :pending="!health.data"
        :failed="health.failed"
        :quiet="i > 0"
        steady
        :testid="`tile-${t.id}`"
        @retry="health.retry()"
      >
        <template #info>
          <p>{{ t.spec.info }}</p>
          <template v-if="t.f?.status === 'partial'">
            <p class="text-muted-foreground">{{ t.f.reason }}.</p>
          </template>
          <p
            v-if="!t.why && t.f && t.f.status !== 'available' && t.f.unlockedBy"
          >
            <span class="text-muted-foreground">Unlocked by </span
            ><DocLinkedText :text="t.f.unlockedBy" />
          </p>
        </template>
      </KpiTile>
    </KpiStrip>
  </div>
</template>
