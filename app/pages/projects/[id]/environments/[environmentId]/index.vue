<script setup lang="ts">
/**
 * Health, the landing view of an environment (B1): four primary tiles in state colour with their
 * drill-down, a secondary row, "Needs attention" (at most 5 linked rows) and one folded "Not
 * measured" line. At most one alert: a rejected key, else a silent agent outside Development.
 * Before the first data the gate shows the empty or waiting state instead.
 */
import type { RouteLocationRaw } from "vue-router";
import DocLinkedText from "@/components/views/DocLinkedText.vue";
import AlertLine from "@/components/views/AlertLine.vue";
import AttentionRows from "@/components/views/AttentionRows.vue";
import EnvironmentGate from "@/components/views/EnvironmentGate.vue";
import InfoPopover from "@/components/views/InfoPopover.vue";
import Sparkline from "@/components/views/Sparkline.vue";
import StateCard from "@/components/views/StateCard.vue";
import ViewError from "@/components/views/ViewError.vue";
import { SIGNAL_CATALOG } from "#shared/capabilities";
import type { Figure, Ratio } from "#shared/data-views";
import { sideTone } from "#shared/environment-status";
import {
  HEALTH_FIGURE_LABEL,
  HEALTH_TILES,
  type HealthSummary,
  type HealthTileId,
} from "#shared/health";
import { ISSUES } from "@/lib/issues";
import { formatDateTime, formatRatio, formatSeconds } from "@/lib/format";
import type { StateTone } from "@/lib/state-tone";

const env = await useEnvironmentView();
useHead({ title: () => `Health · ${env.environmentName} · ctxflow` });

const eid = encodeURIComponent(env.environmentId);
const {
  data: health,
  error,
  refresh,
} = await useFetch<HealthSummary>(`/api/environments/${eid}/health`, {
  query: env.range,
});
env.refreshWhenReady(refresh);

// The status the shell polls (same cache key), seeded by the environment row.
const { status } = useEnvironmentStatus(
  env.environmentId,
  () => env.environment.status,
);

/** The range of the page, kept on every drill-down link. */
const range = computed(() => ({
  ...(env.range.value.from === undefined ? {} : { from: env.range.value.from }),
  ...(env.range.value.to === undefined ? {} : { to: env.range.value.to }),
}));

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
    unit: "chunks",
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
  to: string;
  spark: number[] | null;
  tone: StateTone;
}

const secondary = computed((): SecondaryStat[] => {
  const h = health.value;
  if (!h) return [];
  const used = h.contextUsed.value;
  const lag = h.indexLag.value;
  return [
    {
      id: "turns",
      label: "Turns",
      value: String(h.turns),
      to: env.pathOf("conversations"),
      spark: h.turnsByDay.map((d) => d.turns),
      tone: "neutral",
    },
    {
      id: "context-used",
      label: HEALTH_FIGURE_LABEL["context-used"],
      value: used === null ? "—" : (formatRatio(used.ratio) ?? "—"),
      to: env.pathOf("usage"),
      spark: null,
      tone: "neutral",
    },
    {
      id: "index-lag",
      label: HEALTH_FIGURE_LABEL["index-lag"],
      value: lag?.medianS == null ? "—" : formatSeconds(lag.medianS),
      to: env.pathOf("index-health"),
      spark: null,
      tone: "neutral",
    },
    {
      id: "data-received",
      label: "Data received",
      value: `${h.dataReceived.active}/${h.dataReceived.collected}`,
      to: env.pathOf("data-received"),
      spark: null,
      tone: (status.value?.stopped.length ?? 0) > 0 ? "attention" : "neutral",
    },
  ];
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
  <div class="mx-auto flex max-w-6xl flex-col gap-4 sm:gap-5">
    <h1
      class="text-2xl font-semibold tracking-[-0.02em]"
      data-testid="view-title"
    >
      Health
    </h1>

    <AlertLine
      v-if="alert?.kind === 'rejected'"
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
      v-else-if="alert?.kind === 'silent'"
      tone="attention"
      :action="{ label: 'Data received', to: env.pathOf('data-received') }"
    >
      No data since {{ formatDateTime(alert.since) }}.
    </AlertLine>

    <EnvironmentGate
      :state="env.state.value"
      :caps="env.caps.value"
      :keys-href="env.keysHref"
      :keys="env.keys.value"
      @check="env.recheck"
    >
      <ViewError v-if="error" what="the health figures" @retry="refresh()" />
      <div v-else-if="health" class="flex flex-col gap-4 sm:gap-5">
        <div
          class="grid grid-cols-2 gap-3 lg:grid-cols-4 lg:gap-4"
          data-testid="health-tiles"
        >
          <StateCard
            v-for="t in tiles"
            :key="t.id"
            :title="HEALTH_FIGURE_LABEL[t.id]"
            :value="t.value"
            :tone="t.tone"
            :sub="t.sub"
            :to="t.to"
            :ratio="t.ratio"
            :unavailable="
              t.f.status === 'unavailable' ? { reason: t.f.reason } : undefined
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
          </StateCard>
        </div>

        <ul
          class="grid grid-cols-2 overflow-hidden rounded-lg border border-border bg-card sm:grid-cols-4"
          data-testid="health-secondary"
        >
          <li
            v-for="(s, i) in secondary"
            :key="s.id"
            :class="[
              'border-border',
              i % 2 === 1 && 'border-l',
              i >= 2 && 'border-t sm:border-t-0',
              i === 2 && 'sm:border-l',
            ]"
          >
            <NuxtLink
              :to="s.to"
              class="flex h-full items-center justify-between gap-2 px-4 py-3 transition-colors hover:bg-accent/30"
              :data-testid="`secondary-${s.id}`"
            >
              <span class="flex flex-col">
                <span class="text-xs text-muted-foreground">{{ s.label }}</span>
                <span
                  :class="[
                    'text-lg font-semibold tabular-nums',
                    s.tone === 'attention' && 'text-warning',
                  ]"
                  data-testid="secondary-value"
                  >{{ s.value }}</span
                >
              </span>
              <Sparkline
                v-if="s.spark"
                :values="s.spark"
                class="text-muted-foreground"
              />
            </NuxtLink>
          </li>
        </ul>

        <AttentionRows
          :items="health.attention"
          :more="health.moreAttention"
          :path-of="env.pathOf"
          :range="range"
        />

        <details
          v-if="health.notMeasured.length > 0"
          class="group rounded-lg border border-border px-4 py-2.5 text-sm sm:px-5"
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
                rel="noopener"
                class="text-primary underline-offset-2 hover:underline"
                >{{ SIGNAL_CATALOG[n.signal].name }} guide</a
              >
              <span v-else class="text-muted-foreground">{{
                SIGNAL_CATALOG[n.signal].name
              }}</span>
            </li>
          </ul>
        </details>
      </div>
    </EnvironmentGate>
  </div>
</template>
