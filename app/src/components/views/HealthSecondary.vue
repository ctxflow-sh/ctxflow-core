<script setup lang="ts">
/** The second row of figures of Health, each with a link to the view behind it. */
import { computed } from "vue";
import { RouterLink, useRoute, type RouteLocationRaw } from "vue-router";
import InfoPopover from "@/components/views/InfoPopover.vue";
import KpiStrip from "@/components/views/KpiStrip.vue";
import Pulse from "@/components/views/Pulse.vue";
import Sparkline from "@/components/views/Sparkline.vue";
import { HEALTH_FIGURE_LABEL } from "#shared/health";
import type {
  AnalyticsFigureBodyIndexLagBody,
  AnalyticsHealthBody as Health,
} from "@/generated/api/types.gen";
import type { Figure } from "@/lib/figure";
import { formatPerTurn, formatSeconds, plural } from "@/lib/format";
import type { BlockRead } from "@/lib/overview";
import type { StateTone } from "@/lib/state-tone";

const props = defineProps<{
  health: BlockRead<Health>;
  /** The range of the page, kept on every drill-down link. */
  range: { from: string; to: string };
  pathOf: (segment: string) => string;
  /** Signals that stopped, from the status of the environment. */
  stoppedSignals: number;
}>();

// A preset is remembered by itself; a custom range travels in the link.
const route = useRoute();
const custom = (): boolean =>
  typeof route.query.from === "string" && typeof route.query.to === "string";

const conversations = (issue: string): RouteLocationRaw => ({
  path: props.pathOf("conversations"),
  query: { ...props.range, issue },
});

interface SecondaryStat {
  id: string;
  label: string;
  /** Undefined while it is on its way. */
  value: string | undefined;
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

/** Label and drill-down of each figure, known before the values. */
const FIGURES = {
  turns: { label: "Turns", segment: "conversations", ranged: true },
  "failed-retrievals": {
    label: HEALTH_FIGURE_LABEL["failed-retrievals"],
    segment: "conversations",
    ranged: true,
  },
  "context-delivered": {
    label: HEALTH_FIGURE_LABEL["context-delivered"],
    segment: "usage",
    ranged: true,
  },
  "index-lag": {
    label: HEALTH_FIGURE_LABEL["index-lag"],
    segment: "index-health",
    ranged: true,
  },
  "data-received": {
    label: "Data received",
    segment: "data-received",
    ranged: false,
  },
} as const;

type FigureId = keyof typeof FIGURES;
const IDS: readonly FigureId[] = [
  "turns",
  "failed-retrievals",
  "context-delivered",
  "index-lag",
  "data-received",
];

/** A figure before its value: what it is and where it leads. */
function figure(id: FigureId): SecondaryStat {
  const { label, segment, ranged } = FIGURES[id];
  return {
    id,
    label,
    value: undefined,
    to:
      ranged && custom()
        ? { path: props.pathOf(segment), query: { ...props.range } }
        : props.pathOf(segment),
    spark: null,
    tone: "neutral",
    why: null,
  };
}

const secondary = computed((): SecondaryStat[] => {
  const h = props.health.data;
  if (!h) return IDS.map(figure);
  const delivered = h.contextDelivered.value;
  const failedRetrievals = h.failedRetrievals.value;
  const lag = h.indexLag.value?.fromChange.value;
  return [
    {
      ...figure("turns"),
      value: String(h.turns),
      spark: h.turnsByDay.map((d) => d.turns),
    },
    {
      ...figure("failed-retrievals"),
      value:
        failedRetrievals === null
          ? "—"
          : `${failedRetrievals.numerator} of ${plural(failedRetrievals.denominator, "call")}`,
      to: conversations("failed-retrieval"),
      tone: (failedRetrievals?.numerator ?? 0) > 0 ? "failed" : "neutral",
      why: whyOf(
        h.failedRetrievals,
        "No retrieval, rerank or select calls outside a tool call in this range",
      ),
    },
    {
      ...figure("context-delivered"),
      value: delivered === null ? "—" : formatPerTurn(delivered.perTurn),
      why: whyOf(h.contextDelivered, "No items delivered in this range"),
    },
    {
      ...figure("index-lag"),
      value:
        lag?.medianSeconds == null
          ? "not measured"
          : `median ${formatSeconds(lag.medianSeconds)}`,
      why: indexLagWhy(h.indexLag),
    },
    {
      ...figure("data-received"),
      value: `${h.dataReceived.active}/${h.dataReceived.collected}`,
      tone: props.stoppedSignals > 0 ? "attention" : "neutral",
    },
  ];
});
</script>

<template>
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
            v-if="s.value === undefined"
            class="font-mono text-[15px] font-medium"
            data-testid="tile-placeholder"
            ><Pulse class="w-16"
          /></span>
          <span
            v-else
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
