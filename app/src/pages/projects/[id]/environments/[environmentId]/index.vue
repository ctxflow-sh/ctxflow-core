<script setup lang="ts">
/**
 * Health, the landing view of an environment: four primary tiles in state colour with their
 * drill-down, a secondary row, "Needs attention" (at most 5 linked rows) and one folded "Not
 * measured" line. At most one alert: a rejected key, else a silent agent outside Development.
 * Before the first data the gate shows the empty or waiting state instead.
 */
import EdgePage from "@/components/app/EdgePage.vue";
import { useTitle } from "@vueuse/core";
import { computed } from "vue";
import { RouterLink, type RouteLocationRaw } from "vue-router";
import { useEnvironmentStatus } from "@/composables/useEnvironmentStatus";
import EnvironmentBoundary from "@/components/views/EnvironmentBoundary.vue";
import { useEnvironmentView } from "@/composables/useEnvironmentView";
import { useViewLoading } from "@/composables/useViewLoading";
import { useViewReads, useWindowRead } from "@/composables/useWindowRead";
import DocLinkedText from "@/components/views/DocLinkedText.vue";
import AlertLine from "@/components/views/AlertLine.vue";
import AttentionRows from "@/components/views/AttentionRows.vue";
import EnvironmentGate from "@/components/views/EnvironmentGate.vue";
import HealthKpiGroup from "@/components/views/HealthKpiGroup.vue";
import InfoPopover from "@/components/views/InfoPopover.vue";
import Sparkline from "@/components/views/Sparkline.vue";
import KpiStrip from "@/components/views/KpiStrip.vue";
import KpiTile from "@/components/views/KpiTile.vue";
import BusyRegion from "@/components/views/BusyRegion.vue";
import HealthSkeleton from "@/components/views/skeletons/HealthSkeleton.vue";
import ViewError from "@/components/views/ViewError.vue";
import { SIGNAL_CATALOG } from "#shared/capabilities";
import type { Figure } from "@/lib/figure";
import { sideTone } from "#shared/environment-status";
import {
  HEALTH_FIGURE_LABEL,
  HEALTH_TILES,
  type HealthTileId,
} from "#shared/health";
import { dataGroups, type KpiGroup } from "@/lib/health-data";
import { ISSUES } from "@/lib/issues";
import {
  formatDateTime,
  formatPerTurn,
  plural,
  formatRatio,
  formatSeconds,
} from "@/lib/format";
import type { StateTone } from "@/lib/state-tone";
import RangePicker from "@/components/app/RangePicker.vue";
import { Button } from "@/components/ui/button";
import { RANGE_PRESET_LABEL, presetMs } from "@/lib/range";
import ViewHeader from "@/components/views/ViewHeader.vue";
import {
  getEnvironmentHealthOptions,
  listLedgerEventsOptions,
} from "@/generated/api/@tanstack/vue-query.gen";
import type {
  AnalyticsFigureBodyIndexLagBody,
  AnalyticsRatio as Ratio,
} from "@/generated/api/types.gen";

const env = useEnvironmentView();
useTitle(() => `Health · ${env.environmentName.value} · ctxflow`);

const reads = useViewReads("Health", env);
const {
  data: health,
  error,
  refresh,
} = useWindowRead(reads, {
  query: () =>
    getEnvironmentHealthOptions({
      path: { environmentId: env.environmentId },
      query: { ...env.range.value },
    }),
});
// The newest page of the ledger, for the link to its newest readable event: apart from the figures, a failed read only hides the link.
const { data: ledgerPage } = useWindowRead(reads, {
  query: () =>
    listLedgerEventsOptions({
      path: { environmentId: env.environmentId },
      query: { limit: 1 },
    }),
  secondary: true,
});
// The first event of the newest page: the chain head can be unreadable (hidden trace, purged chain).
const lastEventSeq = computed(() => ledgerPage.value?.events[0]?.seq ?? null);
const loading = useViewLoading(reads);
env.refreshWhenReady(refresh);

// The status the shell polls (same cache key), seeded by the environment row.
const { status } = useEnvironmentStatus(
  env.environmentId,
  () => env.environment.value?.status ?? null,
);

/** The range of the page, kept on every drill-down link. */
const range = computed(() => ({
  from: env.range.value.from,
  to: env.range.value.to,
}));

/** The data side: ingestion, pipelines, artifacts and freshness, each figure with its drill-down. */
const groups = computed(() =>
  health.value
    ? dataGroups(health.value.data, {
        range: range.value,
        pathOf: env.pathOf,
        keysHref: env.keysHref,
        lastEventSeq: lastEventSeq.value,
      })
    : [],
);

/** The groups of the data side that go in one column of the grid, in the order asked. */
function column(ids: KpiGroup["id"][]): KpiGroup[] {
  return ids.flatMap((id) => groups.value.filter((g) => g.id === id));
}

interface TileSpec {
  unit: string;
  /** Tone when the count is above 0 (0 is green). */
  tone: Exclude<StateTone, "ok" | "neutral">;
  to: RouteLocationRaw;
  info: string;
}

const conversations = (issue: string): RouteLocationRaw => ({
  path: env.pathOf("conversations"),
  query: { ...range.value, issue },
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
      path: env.pathOf("documents"),
      query: { ...range.value, tab: "never-retrieved" },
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
  const h = health.value;
  if (!h) return [];
  return HEALTH_TILES.map((id) => {
    const spec = TILE[id];
    const f: Figure<Ratio> = h.tiles[id];
    if (f.value === null)
      return {
        id,
        spec,
        f,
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
      value: formatRatio(f.value.ratio) ?? "—",
      tone: zero ? ("ok" as const) : spec.tone,
      sub: `${f.value.numerator} of ${f.value.denominator} ${spec.unit}`,
      ratio: f.value.ratio,
      to: zero ? undefined : spec.to,
    };
  });
});

interface SecondaryStat {
  id: string;
  label: string;
  value: string;
  to: RouteLocationRaw;
  spark: number[] | null;
  tone: StateTone;
  /** Why there is no value ("—"): the (i) next to the label. */
  why: {
    text: string;
    unlockedBy: string | null;
    docsPath: string | null;
  } | null;
}

/** The (i) of a secondary figure without a value; null when it has one. */
function whyOf(f: Figure<unknown>, empty: string): SecondaryStat["why"] {
  if (f.status === "unavailable")
    return { text: f.reason, unlockedBy: f.unlockedBy, docsPath: f.docsPath };
  return f.value === null
    ? { text: empty, unlockedBy: null, docsPath: null }
    : null;
}

/** The (i) of the index lag: it shows the lag from the source change, never the pipeline time. */
function indexLagWhy(f: AnalyticsFigureBodyIndexLagBody): SecondaryStat["why"] {
  if (f.value === null) return whyOf(f, "");
  const { fromChange } = f.value;
  if (fromChange.value !== null && fromChange.value.medianSeconds === null)
    return {
      text: "No lag could be measured from a source change in this range.",
      unlockedBy: null,
      docsPath: null,
    };
  return whyOf(fromChange, "");
}

const secondary = computed((): SecondaryStat[] => {
  const h = health.value;
  if (!h) return [];
  const delivered = h.contextDelivered.value;
  const failedRetrievals = h.failedRetrievals.value;
  const lag = h.indexLag.value?.fromChange.value;
  return [
    {
      id: "turns",
      label: "Turns",
      value: String(h.turns),
      to: env.pathOf("conversations"),
      spark: h.turnsByDay.map((d) => d.turns),
      tone: "neutral",
      why: null,
    },
    {
      id: "failed-retrievals",
      label: HEALTH_FIGURE_LABEL["failed-retrievals"],
      value:
        failedRetrievals === null
          ? "—"
          : `${failedRetrievals.numerator} of ${plural(failedRetrievals.denominator, "call")}`,
      to: conversations("failed-retrieval"),
      spark: null,
      tone: (failedRetrievals?.numerator ?? 0) > 0 ? "failed" : "neutral",
      why: whyOf(
        h.failedRetrievals,
        "No retrieval, rerank or select calls outside a tool call in this range",
      ),
    },
    {
      id: "context-delivered",
      label: HEALTH_FIGURE_LABEL["context-delivered"],
      value: delivered === null ? "—" : formatPerTurn(delivered.perTurn),
      to: env.pathOf("usage"),
      spark: null,
      tone: "neutral",
      why: whyOf(h.contextDelivered, "No items delivered in this range"),
    },
    {
      id: "index-lag",
      label: HEALTH_FIGURE_LABEL["index-lag"],
      value:
        lag?.medianSeconds == null
          ? "not measured"
          : `median ${formatSeconds(lag.medianSeconds)}`,
      to: env.pathOf("index-health"),
      spark: null,
      tone: "neutral",
      why: indexLagWhy(h.indexLag),
    },
    {
      id: "data-received",
      label: "Data received",
      value: `${h.dataReceived.active}/${h.dataReceived.collected}`,
      to: env.pathOf("data-received"),
      spark: null,
      tone: (status.value?.stopped.length ?? 0) > 0 ? "attention" : "neutral",
      why: null,
    },
  ];
});

/**
 * The range holds no turn although the environment has data: say when the last one came and offer
 * the range that would show it (30 days, when it is in them).
 */
const emptyRange = computed(() => {
  const h = health.value;
  if (!h || h.turns > 0 || h.lastTurnAt === null) return null;
  const preset = env.rangePreset.value;
  const thirty = presetMs("30d");
  const in30d = Date.parse(h.lastTurnAt) >= Date.now() - thirty;
  return {
    last: h.lastTurnAt,
    label:
      preset === "custom"
        ? "in this range"
        : `in the last ${RANGE_PRESET_LABEL[preset]}`,
    offer30d: in30d && (preset === "7d" || preset === "custom"),
  };
});

/** The one alert: a pending key rejection, else a silent agent where silence is a warning. */
const alert = computed(() => {
  const s = status.value;
  if (s === null || env.state.value !== "ready") return null;
  if (s.state === "rejected" && s.rejection !== null)
    return { kind: "rejected" as const, rejection: s.rejection };
  if (
    s.agent.state === "silent" &&
    s.agent.lastEventAt !== null &&
    sideTone("silent", s.kind, "agent") === "attention"
  )
    return { kind: "silent" as const, since: s.agent.lastEventAt };
  return null;
});
</script>

<template>
  <EnvironmentBoundary :env="env">
    <EdgePage>
      <ViewHeader title="Health" />
      <RangePicker
        :preset="env.rangePreset.value"
        :range="env.range.value"
        v-bind="loading.picker.value"
        @select="env.setRange"
        @apply="env.setCustomRange"
      />

      <div v-if="alert" class="border-b border-border px-4 py-2">
        <AlertLine
          v-if="alert.kind === 'rejected'"
          tone="failed"
          :action="{ label: 'Keys', to: env.keysHref }"
        >
          Data rejected: key
          <strong class="font-medium">{{ alert.rejection.keyName }}</strong>
          {{
            alert.rejection.reason === "revoked"
              ? "is revoked and still in use."
              : "is sent with a wrong secret."
          }}
        </AlertLine>
        <AlertLine
          v-else
          tone="attention"
          :action="{ label: 'Data received', to: env.pathOf('data-received') }"
        >
          No data since {{ formatDateTime(alert.since) }}.
        </AlertLine>
      </div>
      <EnvironmentGate
        :state="env.state.value"
        :loading="loading"
        :caps="env.caps.value"
        :keys-href="env.keysHref"
        :keys="env.keys.value"
        @check="env.recheck"
      >
        <ViewError
          v-if="error"
          class="m-4"
          what="the health figures"
          @retry="refresh()"
        />
        <HealthSkeleton v-else-if="loading.skeleton.value && !health" />
        <BusyRegion
          v-else-if="health"
          v-bind="loading.region.value"
          class="flex min-h-0 flex-1 flex-col"
        >
          <section
            v-if="emptyRange"
            class="m-4 flex flex-col gap-3 border border-dashed border-border px-4 py-4 sm:flex-row sm:items-center sm:px-5"
            data-testid="health-empty-range"
          >
            <p class="flex-1 text-sm">
              No turns {{ emptyRange.label }}.
              <span class="text-muted-foreground"
                >Last turn {{ formatDateTime(emptyRange.last) }}.</span
              >
            </p>
            <div class="flex gap-2">
              <Button
                v-if="emptyRange.offer30d"
                variant="outline"
                size="sm"
                data-testid="health-range-30d"
                @click="env.setRange('30d')"
                >Last 30 d</Button
              >
            </div>
          </section>
          <template v-if="!emptyRange">
            <KpiStrip :cols="4" data-testid="health-tiles">
              <KpiTile
                v-for="t in tiles"
                :key="t.id"
                :title="HEALTH_FIGURE_LABEL[t.id]"
                :value="t.value"
                :tone="t.tone"
                :sub="t.sub"
                :to="t.to"
                :ratio="t.ratio"
                :unavailable="
                  t.f.status === 'unavailable'
                    ? { reason: t.f.reason }
                    : undefined
                "
                :testid="`tile-${t.id}`"
              >
                <template #info>
                  <p>{{ t.spec.info }}</p>
                  <template v-if="t.f.status === 'partial'">
                    <p class="text-muted-foreground">{{ t.f.reason }}.</p>
                  </template>
                  <p v-if="t.f.status !== 'available' && t.f.unlockedBy">
                    <span class="text-muted-foreground">Unlocked by </span
                    ><DocLinkedText :text="t.f.unlockedBy" />
                  </p>
                </template>
              </KpiTile>
            </KpiStrip>

            <KpiStrip :cols="5" data-testid="health-secondary">
              <div
                v-for="s in secondary"
                :key="s.id"
                class="relative border-r border-b border-border"
              >
                <InfoPopover
                  v-if="s.why"
                  :label="s.label"
                  :text="s.why.text"
                  :unlocked-by="s.why.unlockedBy"
                  :docs-path="s.why.docsPath"
                  class="absolute top-2 right-2.5 z-10"
                  :testid="`secondary-${s.id}-info`"
                />
                <RouterLink
                  :to="s.to"
                  class="flex h-full items-center justify-between gap-2 px-4 py-2 transition-colors hover:bg-accent/30"
                  :data-testid="`secondary-${s.id}`"
                >
                  <span class="flex min-w-0 flex-col">
                    <span
                      class="truncate pr-5 text-xs text-muted-foreground"
                      data-testid="secondary-label"
                      >{{ s.label }}</span
                    >
                    <span
                      :class="[
                        'font-mono text-[15px] font-medium tabular-nums',
                        s.tone === 'attention' && 'text-warning',
                        s.tone === 'failed' && 'text-destructive',
                      ]"
                      data-testid="secondary-value"
                      >{{ s.value }}</span
                    >
                  </span>
                  <Sparkline
                    v-if="s.spark"
                    :values="s.spark"
                    class="shrink-0 text-muted-foreground"
                  />
                </RouterLink>
              </div>
            </KpiStrip>
          </template>

          <div
            class="grid grid-cols-1 md:grid-cols-2 lg:min-h-0 lg:flex-1 lg:grid-cols-3 lg:overflow-auto"
          >
            <div
              class="flex flex-col border-b border-border md:border-r lg:border-b-0"
            >
              <AttentionRows
                v-if="!emptyRange"
                :items="health.attention"
                :more="health.moreAttention"
                :path-of="env.pathOf"
                :range="range"
              />
              <HealthKpiGroup
                v-for="g in column(['freshness'])"
                :key="g.id"
                :group="g"
                :class="!emptyRange && 'border-t border-border'"
              />
            </div>
            <div
              class="flex flex-col border-b border-border lg:border-r lg:border-b-0"
            >
              <HealthKpiGroup
                v-for="g in column(['ingest', 'artifacts'])"
                :key="g.id"
                :group="g"
                class="not-first:border-t not-first:border-border"
              />
            </div>
            <div
              class="flex flex-col border-b border-border md:col-span-2 lg:col-span-1 lg:border-b-0"
            >
              <HealthKpiGroup
                v-for="g in column(['pipelines'])"
                :key="g.id"
                :group="g"
              />
            </div>
          </div>

          <details
            v-if="health.notMeasured.length > 0"
            class="group border-t border-border px-4 py-2 text-[13px]"
            data-testid="not-measured"
          >
            <summary
              class="flex cursor-pointer list-none flex-wrap items-center gap-1.5 text-muted-foreground"
            >
              <span
                class="size-2 rounded-full bg-muted-foreground/60"
                aria-hidden="true"
              />
              Not measured:
              {{ health.notMeasured.map((n) => n.label).join(", ") }}
              <span class="text-primary">— how to enable</span>
              <InfoPopover
                label="not measured"
                text="Each figure needs data your environment does not send yet."
              />
            </summary>
            <ul class="mt-2 flex flex-col gap-1 pl-3.5">
              <li
                v-for="n in health.notMeasured"
                :key="n.figure"
                :data-testid="`not-measured-${n.figure}`"
              >
                {{ n.label }}:
                <a
                  v-if="n.docsPath"
                  :href="n.docsPath"
                  target="_blank"
                  rel="noopener noreferrer"
                  class="text-primary underline-offset-2 hover:underline"
                  >{{ SIGNAL_CATALOG[n.signal].name }} guide</a
                >
                <span v-else class="text-muted-foreground">{{
                  SIGNAL_CATALOG[n.signal].name
                }}</span>
              </li>
            </ul>
          </details>
        </BusyRegion>
      </EnvironmentGate>
    </EdgePage>
  </EnvironmentBoundary>
</template>
