<script setup lang="ts">
/**
 * Mockup (UX pass, phase 3, B1 + M5): Health, the landing of an environment and where `/` sends a
 * returning user. Four primary tiles in state colour with their drill-down, a secondary row,
 * "Needs attention" (at most 5 linked rows) and one folded "Not measured" line. `?state=` picks
 * the scenario: issues, healthy, waiting, rejected, silent, partial. Rendered inside the proposed
 * shell (sidebar, context bar with the ingest status line), so it has no default layout.
 */
import type { RouteLocationRaw } from "vue-router";
import AlertLine from "@/components/design/ux/AlertLine.vue";
import AttentionRows from "@/components/design/ux/AttentionRows.vue";
import MockupBar from "@/components/design/ux/MockupBar.vue";
import Sparkline from "@/components/design/ux/Sparkline.vue";
import StateCard from "@/components/design/ux/StateCard.vue";
import UxShell from "@/components/design/ux/UxShell.vue";
import WaitingLine from "@/components/design/ux/WaitingLine.vue";
import InfoPopover from "@/components/views/InfoPopover.vue";
import DocLinkedText from "@/components/views/DocLinkedText.vue";
import { SIGNAL_CATALOG } from "#shared/capabilities";
import type { Figure, Ratio } from "#shared/data-views";
import { ISSUES, type StateTone } from "@/design/ux-p1";
import {
  HEALTH_SCENARIOS,
  HEALTH_TILES,
  SCENARIOS,
  scenarioOf,
  withStatus,
  type HealthTileId,
} from "@/design/ux-p3";
import { formatDateTime, formatRatio, formatSeconds } from "@/lib/format";

definePageMeta({ layout: false });
useHead({ title: "Health · UX phase 3 · ctxflow" });

const param = useQueryParam();
const state = computed(() => scenarioOf(param("state")));
const sc = computed(() => SCENARIOS[state.value]);
const health = computed(() => sc.value.health);
const environments = computed(() => withStatus(sc.value.status));

const STATES = computed(() =>
  HEALTH_SCENARIOS.map((s) => ({
    label: s,
    to: { query: { state: s } },
    current: s === state.value,
  })),
);

interface TileSpec {
  title: string;
  unit: string;
  /** Tone when the count is above 0 (0 is green). */
  tone: Exclude<StateTone, "ok" | "neutral">;
  to: RouteLocationRaw;
  info: string;
}

const TILE: Record<HealthTileId, TileSpec> = {
  stale: {
    title: "Stale context",
    unit: "chunks",
    tone: "attention",
    to: { path: "/design/ux-conversations", query: { issue: "stale" } },
    info: ISSUES.stale.info,
  },
  "missing-retrieval": {
    title: "Missing retrieval",
    unit: "turns",
    tone: "attention",
    to: {
      path: "/design/ux-conversations",
      query: { issue: "missing-retrieval" },
    },
    info: ISSUES["missing-retrieval"].info,
  },
  "never-retrieved": {
    title: "Never retrieved",
    unit: "documents",
    tone: "attention",
    to: "/design/never-retrieved",
    info: "Documents in the index that no agent retrieved in the range.",
  },
  "failed-tools": {
    title: "Failed tools",
    unit: "calls",
    tone: "failed",
    to: { path: "/design/ux-conversations", query: { issue: "failed-tool" } },
    info: ISSUES["failed-tool"].info,
  },
};

const tiles = computed(() => {
  const h = health.value;
  if (h === null) return [];
  return HEALTH_TILES.map((id) => {
    const spec = TILE[id];
    const f: Figure<Ratio> = h.tiles[id];
    if (f.value === null)
      return {
        id,
        spec,
        f,
        value: "—",
        tone: "neutral" as const,
        sub: "Not measured",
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

const turns = computed(
  () => health.value?.turnsByDay.reduce((n, d) => n + d.turns, 0) ?? 0,
);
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
  if (h === null) return [];
  const used = h.contextUsed.value;
  const lag = h.indexLag.value;
  const stoppedCount = sc.value.status.stopped.length;
  return [
    {
      id: "turns",
      label: "Turns",
      value: String(turns.value),
      to: "/design/ux-conversations",
      spark: h.turnsByDay.map((d) => d.turns),
      tone: "neutral",
    },
    {
      id: "context-used",
      label: "Context used",
      value: used === null ? "—" : (formatRatio(used.ratio) ?? "—"),
      to: "/design/ux-usage",
      spark: null,
      tone: "neutral",
    },
    {
      id: "index-lag",
      label: "Index lag",
      value: lag?.medianS == null ? "—" : formatSeconds(lag.medianS),
      to: "/design/index-health",
      spark: null,
      tone: "neutral",
    },
    {
      id: "data-received",
      label: "Data received",
      value: `${h.dataReceived.active}/${h.dataReceived.collected}`,
      to: "/design/ux-shell",
      spark: null,
      tone: stoppedCount > 0 ? "attention" : "neutral",
    },
  ];
});
</script>

<template>
  <div
    class="[--muted-foreground:#4b545d] dark:[--muted-foreground:#b4bac3]"
    data-proposed-token="muted-foreground"
  >
    <UxShell active="health" :environments="environments">
      <template #mockup>
        <MockupBar :states="STATES" :phase="3" />
      </template>

      <div :key="state" class="mx-auto flex max-w-6xl flex-col gap-4 sm:gap-5">
        <h1
          class="text-2xl font-semibold tracking-[-0.02em]"
          data-testid="view-title"
        >
          Health
        </h1>

        <AlertLine
          v-if="sc.status.state === 'rejected' && sc.status.rejection"
          tone="failed"
          :action="{ label: 'Keys', to: '/design/ux-keys?state=rejected' }"
        >
          Data rejected: key
          <strong class="font-medium">{{ sc.status.rejection.keyName }}</strong>
          is revoked and still in use.
        </AlertLine>
        <AlertLine
          v-else-if="sc.status.state === 'silent' && sc.status.lastEventAt"
          tone="attention"
          :action="{
            label: 'Data received',
            to: '/design/ux-shell?state=silent',
          }"
        >
          No data since {{ formatDateTime(sc.status.lastEventAt) }}.
        </AlertLine>

        <WaitingLine v-if="health === null" :caps="sc.caps" />

        <template v-else>
          <div
            class="grid grid-cols-2 gap-3 lg:grid-cols-4 lg:gap-4"
            data-testid="health-tiles"
          >
            <StateCard
              v-for="t in tiles"
              :key="t.id"
              :title="t.spec.title"
              :value="t.value"
              :tone="t.tone"
              :sub="t.sub"
              :to="t.to"
              :ratio="t.ratio"
              :testid="`tile-${t.id}`"
            >
              <template #info>
                <p>{{ t.spec.info }}</p>
                <template v-if="t.f.status !== 'available'">
                  <p class="text-muted-foreground">{{ t.f.reason }}.</p>
                  <p v-if="t.f.unlockedBy">
                    <span class="text-muted-foreground">Unlocked by </span
                    ><DocLinkedText :text="t.f.unlockedBy" />
                  </p>
                  <NuxtLink
                    v-if="t.f.docsPath"
                    :to="t.f.docsPath"
                    class="text-primary underline underline-offset-2"
                    >How to enable</NuxtLink
                  >
                </template>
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
                  <span class="text-xs text-muted-foreground">{{
                    s.label
                  }}</span>
                  <span
                    :class="[
                      'text-lg font-semibold tabular-nums',
                      s.tone === 'attention' && 'text-warning',
                    ]"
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
          />

          <details
            v-if="health.notMeasured.length > 0"
            class="group rounded-lg border border-border px-4 py-2.5 text-sm sm:px-5"
            data-testid="not-measured"
          >
            <summary
              class="flex cursor-pointer list-none items-center gap-1.5 text-muted-foreground"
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
              <li v-for="n in health.notMeasured" :key="n.label">
                {{ n.label }}:
                <NuxtLink
                  v-if="n.docsPath"
                  :to="n.docsPath"
                  class="text-primary underline-offset-2 hover:underline"
                  >{{ SIGNAL_CATALOG[n.signal].name }} guide</NuxtLink
                >
              </li>
            </ul>
          </details>
        </template>
      </div>
    </UxShell>
  </div>
</template>
