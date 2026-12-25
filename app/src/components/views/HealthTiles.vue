<script setup lang="ts">
/**
 * The four Health figures in state colour with their drill-down, as Overview and the Context tab show them.
 */
import { computed } from "vue";
import type { RouteLocationRaw } from "vue-router";
import DocLinkedText from "@/components/views/DocLinkedText.vue";
import KpiStrip from "@/components/views/KpiStrip.vue";
import KpiTile from "@/components/views/KpiTile.vue";
import {
  useDrillDownLinks,
  type DrillDown,
} from "@/composables/useDrillDownLinks";
import {
  HEALTH_FIGURE_LABEL,
  HEALTH_TILES,
  type HealthTileId,
} from "#shared/health";
import type {
  AnalyticsHealthBody as Health,
  AnalyticsRatio as Ratio,
} from "@/generated/api/types.gen";
import type { Figure } from "@/lib/figure";
import { ISSUES } from "@/lib/issues";
import { missingSignal } from "@/lib/missing-signal";
import type { BlockRead } from "@/lib/overview";
import { shareOf } from "@/lib/share-tile";
import type { StateTone } from "@/lib/state-tone";

const props = defineProps<DrillDown & { health: BlockRead<Health> }>();
const { conversations } = useDrillDownLinks(props);

interface TileSpec {
  unit: string;
  /** Tone when the count is above 0 (0 is green). */
  tone: Exclude<StateTone, "ok" | "neutral">;
  to: RouteLocationRaw;
  info: string;
}

const specs = computed((): Record<HealthTileId, TileSpec> => ({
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
      // By chunks: the level the tile counts.
      query: { ...props.range, tab: "never-retrieved", level: "chunks" },
    },
    info: "Chunks in the index that no agent retrieved in the range.",
  },
  "failed-tools": {
    unit: "calls",
    tone: "failed",
    to: conversations("failed-tool"),
    info: ISSUES["failed-tool"].info,
  },
}));

const tiles = computed(() => {
  const h = props.health.data;
  return HEALTH_TILES.map((id) => {
    const spec = specs.value[id];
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
    const share = shareOf(f.value, spec.unit, spec.tone);
    return {
      id,
      spec,
      f,
      why,
      ...share,
      to: share.tone === "ok" ? undefined : spec.to,
    };
  });
});
</script>

<template>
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
        <p v-if="!t.why && t.f && t.f.status !== 'available' && t.f.unlockedBy">
          <span class="text-muted-foreground">Unlocked by </span
          ><DocLinkedText :text="t.f.unlockedBy" />
        </p>
      </template>
    </KpiTile>
  </KpiStrip>
</template>
