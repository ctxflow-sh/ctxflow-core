<script setup lang="ts">
/**
 * The four figures of the Context tab under the Health tiles: turns with stale context, failed retrieval calls,
 * items per turn and the lag from a source change. All come from Health.
 */
import { computed } from "vue";
import { RouterLink, type RouteLocationRaw } from "vue-router";
import {
  useDrillDownLinks,
  type DrillDown,
} from "@/composables/useDrillDownLinks";
import type { AnalyticsHealthBody as Health } from "@/generated/api/types.gen";
import { formatPerTurn, formatSeconds } from "@/lib/format";
import { ISSUES } from "@/lib/issues";
import { missingSignal } from "@/lib/missing-signal";
import type { BlockRead } from "@/lib/overview";
import { shareOf } from "@/lib/share-tile";
import type { StateTone } from "@/lib/state-tone";
import { HEALTH_FIGURE_LABEL } from "#shared/health";
import DocLinkedText from "@/components/views/DocLinkedText.vue";
import KpiStrip from "@/components/views/KpiStrip.vue";
import KpiTile from "@/components/views/KpiTile.vue";

const props = defineProps<DrillDown & { health: BlockRead<Health> }>();
const { conversations, view } = useDrillDownLinks(props);

/** Why a figure is not measured. */
interface Why {
  reason: string | null;
  unlockedBy: string | null;
  docsPath: string | null;
}

interface Tile {
  id: string;
  title: string;
  value?: string;
  sub?: string;
  tone: StateTone;
  /** 0..1 for the figures that are a share. */
  ratio?: number;
  to: RouteLocationRaw;
  /** What the link says when there is no value to make it from. */
  linkText: string;
  unavailable?: Why;
  /** What the value leaves out, when it covers only a part. */
  partial?: string;
}

/** What a tile says about the coverage of its figure. */
function partialOf(f: { status: string; reason: string | null }) {
  return f.status === "partial" && f.reason !== null ? f.reason : undefined;
}

function staleTurns(h: Health | null | undefined): Tile {
  const base: Tile = {
    id: "context-stale-turns",
    title: "Turns with stale context",
    tone: "neutral",
    ratio: 0,
    to: conversations("stale"),
    linkText: "Conversations",
  };
  if (!h) return base;
  const f = h.data.freshness;
  const turns = f.value?.turns;
  if (!turns || turns.denominator === 0) {
    const why = missingSignal(h, "stale");
    return {
      ...base,
      unavailable: {
        reason:
          why?.text ??
          f.reason ??
          "No turn with a known source state in this range",
        unlockedBy: why ? null : f.unlockedBy,
        docsPath: why?.docsPath ?? f.docsPath,
      },
    };
  }
  return {
    ...base,
    ...shareOf(turns, "turns", "attention"),
    partial: partialOf(f),
  };
}

function failedRetrievals(h: Health | null | undefined): Tile {
  const base: Tile = {
    id: "context-failed-retrievals",
    title: HEALTH_FIGURE_LABEL["failed-retrievals"],
    tone: "neutral",
    ratio: 0,
    to: conversations("failed-retrieval"),
    linkText: "Conversations",
  };
  if (!h) return base;
  const f = h.failedRetrievals;
  if (f.value === null) return { ...base, unavailable: f };
  return {
    ...base,
    ...shareOf(f.value, "calls", "failed"),
    partial: partialOf(f),
  };
}

function itemsPerTurn(h: Health | null | undefined): Tile {
  const base: Tile = {
    id: "context-items-per-turn",
    title: HEALTH_FIGURE_LABEL["context-delivered"],
    tone: "neutral",
    to: view("usage"),
    linkText: "Context quality",
  };
  if (!h) return base;
  const f = h.contextDelivered;
  if (f.value === null) return { ...base, unavailable: f };
  return {
    ...base,
    value: formatPerTurn(f.value.perTurn),
    sub: "average",
    partial: partialOf(f),
  };
}

function indexLag(h: Health | null | undefined): Tile {
  const base: Tile = {
    id: "context-index-lag",
    title: HEALTH_FIGURE_LABEL["index-lag"],
    tone: "neutral",
    to: view("index-health"),
    linkText: "Index",
  };
  if (!h) return base;
  // The lag from the source change, never the pipeline time.
  const f = h.indexLag.value?.fromChange ?? h.indexLag;
  if (f.value === null) return { ...base, unavailable: f };
  const lag = h.indexLag.value?.fromChange.value;
  if (!lag || lag.medianSeconds === null) {
    return {
      ...base,
      unavailable: {
        reason: "No lag could be measured from a source change in this range",
        unlockedBy: null,
        docsPath: null,
      },
    };
  }
  return {
    ...base,
    value: formatSeconds(lag.medianSeconds),
    sub:
      lag.p95Seconds === null
        ? "median"
        : `median, p95 ${formatSeconds(lag.p95Seconds)}`,
    partial: partialOf(f),
  };
}

const INFO: Partial<Record<string, string>> = {
  "context-stale-turns":
    "Turns that got an item with a stale source, of the turns with a known source state.",
  "context-failed-retrievals": ISSUES["failed-retrieval"].info,
};

/** One rule for the four links: the title, then the figure and the text of the link as they show. */
function linkLabel(t: Tile): string {
  const shown = t.value === undefined ? t.linkText : `${t.value} ${t.sub}`;
  return `${t.title}: ${shown}`;
}

const tiles = computed(() => {
  const h = props.health.data;
  return [staleTurns(h), failedRetrievals(h), itemsPerTurn(h), indexLag(h)].map(
    (t) => ({
      ...t,
      info: INFO[t.id],
      linkLabel: linkLabel(t),
    }),
  );
});
</script>

<template>
  <KpiStrip :cols="4" data-testid="context-tiles">
    <KpiTile
      v-for="t in tiles"
      :key="t.id"
      :title="t.title"
      :value="t.value"
      :tone="t.tone"
      :sub="t.sub"
      :to="t.to"
      :link-label="t.linkLabel"
      :ratio="t.ratio"
      :info="t.info"
      :unavailable="t.unavailable"
      :unlocked-by="t.unavailable?.unlockedBy"
      :docs-path="t.unavailable?.docsPath"
      :pending="!health.data"
      :failed="health.failed"
      quiet
      steady
      :testid="t.id"
      @retry="health.retry()"
    >
      <template v-if="t.partial" #info>
        <p class="text-muted-foreground">
          <DocLinkedText :text="t.partial" />.
        </p>
      </template>
      <template #note>
        <RouterLink
          :to="t.to"
          :aria-label="t.linkLabel"
          class="block w-fit text-xs text-primary underline-offset-2 hover:underline"
          data-testid="card-drilldown"
          >{{ t.linkText }} →</RouterLink
        >
      </template>
    </KpiTile>
  </KpiStrip>
</template>
