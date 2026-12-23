<script setup lang="ts">
/**
 * Usage overview on the card pattern: stale context and the context delivered to the model first
 * (items, per turn, turns by items, documents delivered most), the issues as linked rows, and the
 * trace quality figures on top. Every count with a list behind it opens Conversations (or
 * Documents) filtered; codes and the "how far to trust it" figures live behind the (i).
 */
import { RouterLink } from "vue-router";
import { computed } from "vue";
import { ChevronRight } from "@lucide/vue";
import type { RouteLocationRaw } from "vue-router";
import { METRIC_CATALOG, METRIC_NAME, type MetricId } from "#shared/metrics";
import { OMISSION_CATALOG } from "#shared/omissions";
import IssueRows from "@/components/views/IssueRows.vue";
import MissingSignalGroups from "@/components/views/MissingSignalGroups.vue";
import KpiStrip from "@/components/views/KpiStrip.vue";
import KpiTile from "@/components/views/KpiTile.vue";
import Panel from "@/components/views/Panel.vue";
import PanelHeader from "@/components/views/PanelHeader.vue";
import SelectionSteps from "@/components/views/SelectionSteps.vue";
import StoppedSignals from "@/components/views/StoppedSignals.vue";
import { ISSUE_LIST, type IssueSlug } from "@/lib/issues";
import {
  documentName,
  documentNameClass,
  formatPerTurn,
  formatRatio,
} from "@/lib/format";
import { groupBySignal, groupedCodes, stoppedSignals } from "@/lib/signals";
import type { StateTone } from "@/lib/state-tone";
import type {
  AnalyticsEnvironmentMetricsBody as EnvironmentMetrics,
  AnalyticsIssueCounts as IssueCounts,
  AnalyticsMetricResultBody as MetricResult,
  AnalyticsOmissionSummaryBody as OmissionSummary,
  AnalyticsDeliveredBody as Delivered,
  AnalyticsSelectionStepsBody as Selections,
  AnalyticsEnvironmentCapabilitiesBody as EnvironmentCapabilities,
} from "@/generated/api/types.gen";

const emit = defineEmits<{
  retryCounts: [];
  newerSteps: [];
  olderSteps: [];
}>();
const props = defineProps<{
  metrics: EnvironmentMetrics;
  omissions: OmissionSummary;
  /** Items (chunks and records) given to the model in the range. */
  delivered: Delivered;
  /** One page of what the steps between the search and the model left out. */
  selections: Selections;
  /** Says that the steps cover less than the range picked; null when they cover all of it. */
  stepsNote?: string | null;
  /** A page of steps above the shown one exists. */
  hasNewerSteps?: boolean;
  /** The page is reading. */
  busy?: boolean;
  /**
   * Signals of the environment. With it, the items that miss a signal fold into one line per
   * signal (unless the whole part is unavailable, which keeps the full cards).
   */
  caps?: EnvironmentCapabilities;
  /** Conversations with each issue, for the bars; null while it is not known. */
  issueCounts: IssueCounts | null;
  /** The issue counts could not be loaded: the issue rows say so where the bars would be. */
  countsFailed?: boolean;
  /** Conversations list of the environment: the issues link to it as `?issue=`. */
  conversationsPath: string;
  /** The applied range (ISO 8601 bounds): the links carry it, so the list is the slice the figure counts. */
  range: { from: string; to: string };
  /** Documents of the environment: "Chunks delivered" links to it. */
  documentsPath: string;
}>();

/** At or above this share a trace-quality figure is ok (green); below it needs attention (amber). */
const OK_FROM = 0.95;

const SHOWN: MetricId[] = [
  "retrievals-with-ids",
  "tool-calls-linked",
  "turns-rebuilt",
  "stale-context",
];
const byId = computed(
  () => new Map(props.metrics.metrics.map((m) => [m.id, m])),
);

/** Metrics and omission kinds that miss a signal, one group per signal; empty when none is available. */
const metricGroups = computed(() => {
  const { caps } = props;
  const shown = SHOWN.flatMap((id) => byId.value.get(id) ?? []);
  if (caps === undefined || shown.every((m) => m.status === "unavailable")) {
    return [];
  }
  return groupBySignal(
    caps,
    shown
      .filter((m) => m.status === "unavailable")
      .map((m) => ({
        code: m.id,
        label: METRIC_NAME[m.id],
        requires: METRIC_CATALOG[m.id].requires,
      })),
  );
});
const omissionGroups = computed(() => {
  const { caps } = props;
  if (
    caps === undefined ||
    props.omissions.kinds.every((k) => k.status === "unavailable")
  ) {
    return [];
  }
  return groupBySignal(
    caps,
    props.omissions.kinds
      .filter((k) => k.status === "unavailable")
      .map((k) => ({
        code: k.kind,
        label: k.label,
        requires: OMISSION_CATALOG[k.kind].requires,
      })),
  );
});
/** Stopped signals the shown metrics and omission kinds need: one warning, the figures stay. */
const stopped = computed(() =>
  props.caps === undefined
    ? []
    : stoppedSignals(props.caps, [
        ...new Set([
          ...SHOWN.flatMap((id) => METRIC_CATALOG[id].requires),
          ...props.omissions.kinds.flatMap(
            (k) => OMISSION_CATALOG[k.kind].requires,
          ),
        ]),
      ]),
);
const hiddenMetrics = computed(() => groupedCodes(metricGroups.value));
const hiddenKinds = computed(() => groupedCodes(omissionGroups.value));

/** A metric to show as a card: present and not folded into a missing-signal line. */
function cardOf(id: MetricId): MetricResult | null {
  return hiddenMetrics.value.has(id) ? null : (byId.value.get(id) ?? null);
}
const stale = computed(() => cardOf("stale-context"));
const content = computed(() => props.delivered.result.value);
const noDelivered = computed(() =>
  props.delivered.result.status === "unavailable"
    ? { reason: props.delivered.result.reason }
    : undefined,
);
/** Turns that were delivered at least one item, over the turns of the range. */
const withContext = computed(() => {
  const c = content.value;
  const none = c?.distribution.find((b) => b.label === "0")?.turns ?? 0;
  return c === null || c.turns === 0 ? 0 : (c.turns - none) / c.turns;
});
/** Widest bucket, the full width of the bars of "Turns by items". */
const widest = computed(() =>
  Math.max(1, ...(content.value?.distribution.map((b) => b.turns) ?? [])),
);
const QUALITY = [
  {
    id: "retrievals-with-ids",
    title: METRIC_NAME["retrievals-with-ids"],
    unit: "retrieval calls and record reads",
  },
  {
    id: "tool-calls-linked",
    // The Tools page counts every call; this one only those the server saw.
    title: `Server ${METRIC_NAME["tool-calls-linked"].toLowerCase()}`,
    unit: "server tool calls",
  },
  { id: "turns-rebuilt", title: METRIC_NAME["turns-rebuilt"], unit: "turns" },
] as const;
const quality = computed(() =>
  QUALITY.flatMap((q) => {
    const metric = cardOf(q.id);
    return metric === null ? [] : [{ ...q, metric }];
  }),
);
const kinds = computed(() =>
  props.omissions.kinds.filter((k) => !hiddenKinds.value.has(k.kind)),
);
/** An issue kind is not available, folded into a line, or counted on part of the range: the list is partial. */
const partialIssues = computed(() =>
  ISSUE_LIST.some((i) =>
    props.omissions.kinds.some(
      (k) =>
        k.kind === i.kind &&
        (k.status === "unavailable" || k.partialReason !== null),
    ),
  ),
);

/** A figure with something to count: not unavailable, and not a 0 denominator that came with a reason. */
const measured = (m: MetricResult): boolean =>
  m.status !== "unavailable" &&
  m.numerator !== null &&
  m.denominator !== null &&
  !(m.denominator === 0 && m.reason !== null);
const unavailableOf = (
  m: MetricResult,
): { reason: string | null } | undefined =>
  measured(m) ? undefined : { reason: m.reason };
const pct = (m: MetricResult): string => formatRatio(m.ratio) ?? "n/a";
/** "3.2 per turn": items over turns, one decimal. */
const perTurn = (n: number | null): string =>
  n === null ? "n/a" : `${formatPerTurn(n)} per turn`;
/** "12 of 61 items": the figure behind a ratio, "n/a" when it was not measured. */
function of(m: MetricResult | null, unit: string): string {
  if (m === null || !measured(m)) return "n/a";
  const counts = `${m.numerator} of ${m.denominator}`;
  return unit === "" ? counts : `${counts} ${unit}`;
}
/** Trace quality is ok from `OK_FROM`, needs attention below it, and is grey when it has no ratio. */
function qualityTone(m: MetricResult): StateTone {
  if (m.ratio === null) return "neutral";
  return m.ratio >= OK_FROM ? "ok" : "attention";
}

/** The range as link query; Conversations reads the full times, and `active` counts any activity in it. */
const rangeQuery = computed(() => ({
  from: props.range.from,
  to: props.range.to,
}));
const toConversations = (issue: IssueSlug): RouteLocationRaw => ({
  path: props.conversationsPath,
  query: { issue, ...rangeQuery.value, dateMode: "active" },
});
const toDocuments = computed<RouteLocationRaw>(() => ({
  path: props.documentsPath,
  query: rangeQuery.value,
}));
/** The conversations that were delivered a chunk of the document. */
const toDocumentConversations = (sourceId: string): RouteLocationRaw => ({
  path: props.conversationsPath,
  query: { document: sourceId, ...rangeQuery.value, dateMode: "active" },
});
</script>

<template>
  <div class="flex flex-col">
    <div v-if="stopped.length > 0" class="border-b border-border px-4 py-2">
      <StoppedSignals :signals="stopped" />
    </div>
    <Panel
      v-if="quality.length > 0"
      class="border-b border-border"
      data-testid="trace-quality"
    >
      <template #header><PanelHeader title="Trace quality" /></template>
      <KpiStrip :cols="3" class="border-b-0">
        <KpiTile
          v-for="q in quality"
          :key="q.id"
          :title="q.title"
          :value="pct(q.metric)"
          :tone="qualityTone(q.metric)"
          :sub="of(q.metric, q.unit)"
          :ratio="q.metric.ratio ?? 0"
          :unavailable="unavailableOf(q.metric)"
          :testid="`card-${q.id.toLowerCase()}`"
        >
          <template #info>
            <p>{{ q.metric.definition }}</p>
            <p class="text-xs text-muted-foreground">
              Green from {{ OK_FROM * 100 }} %.
            </p>
          </template>
        </KpiTile>
      </KpiStrip>
    </Panel>
    <div class="flex flex-col" data-testid="usage-grid">
      <div class="flex flex-col">
        <KpiStrip v-if="stale || delivered" :cols="2" data-testid="usage-cards">
          <KpiTile
            v-if="stale"
            :title="METRIC_NAME['stale-context']"
            :value="pct(stale)"
            :tone="(stale.numerator ?? 0) > 0 ? 'attention' : 'ok'"
            :sub="of(stale, 'items with a known source state')"
            :to="measured(stale) ? toConversations('stale') : undefined"
            :ratio="stale.ratio ?? 0"
            :unavailable="unavailableOf(stale)"
            testid="card-stale"
          >
            <template #info>
              <p>
                Items (chunks and records) whose source had changed or was
                deleted when the agent got them, over items with a known source
                state.
              </p>
              <dl
                v-if="stale.coverage"
                class="grid grid-cols-[1fr_auto] gap-x-4 gap-y-0.5 text-muted-foreground tabular-nums"
              >
                <dt>Known state</dt>
                <dd>
                  {{ stale.coverage.known }} of {{ stale.coverage.total }}
                </dd>
                <dt>Ambiguous</dt>
                <dd>{{ stale.coverage.ambiguous }}</dd>
                <dt>Sources checked</dt>
                <dd>
                  {{ stale.coverage.sources.known }} of
                  {{ stale.coverage.sources.retrieved }}
                </dd>
              </dl>
            </template>
          </KpiTile>
          <KpiTile
            title="Items delivered"
            :value="content === null ? undefined : String(content.chunks)"
            tone="neutral"
            :sub="
              content === null
                ? undefined
                : `chunks and records · ${perTurn(content.perTurn)} · ${content.turns} ${content.turns === 1 ? 'turn' : 'turns'}`
            "
            :to="content === null ? undefined : toDocuments"
            :ratio="withContext"
            :unavailable="noDelivered"
            testid="card-delivered"
          >
            <template #info>
              <p>
                Items (chunks and records) that a retrieval or tool call of the
                turn gave to the model, counted once per turn. An item that a
                later step of the turn discarded is not counted, unless the turn
                got it again after that step. It says what the model was given,
                not what it did with it.
              </p>
              <p class="text-xs text-muted-foreground">
                The bar is the share of turns that were given at least one item.
              </p>
            </template>
          </KpiTile>
        </KpiStrip>
        <div
          v-if="metricGroups.length > 0"
          class="border-b border-border px-4 py-2"
        >
          <MissingSignalGroups
            :groups="metricGroups"
            noun="metrics"
            part="metrics"
            testid="group-usage-metrics"
          />
        </div>
        <div
          v-if="content !== null && content.turns > 0"
          class="grid border-b border-border"
          :class="content.topDocuments.length > 0 && 'md:grid-cols-2'"
          data-testid="delivered-detail"
        >
          <Panel
            :class="
              content.topDocuments.length > 0 && 'border-border md:border-r'
            "
          >
            <template #header>
              <PanelHeader title="Turns by items delivered" />
            </template>
            <ul class="py-1" data-testid="delivered-distribution">
              <li
                v-for="b in content.distribution"
                :key="b.label"
                class="grid grid-cols-[2.5rem_minmax(0,1fr)_3rem] items-center gap-3 px-3.5 py-1.5 text-[13px]"
                :data-testid="`delivered-bucket-${b.label}`"
              >
                <span class="font-mono text-muted-foreground tabular-nums">{{
                  b.label
                }}</span>
                <span class="h-1.5 overflow-hidden rounded-full bg-muted">
                  <span
                    class="block h-full rounded-full bg-foreground/50"
                    :style="{
                      width: `${Math.round((b.turns / widest) * 100)}%`,
                    }"
                  />
                </span>
                <span class="text-right font-mono tabular-nums">{{
                  b.turns
                }}</span>
              </li>
            </ul>
          </Panel>
          <Panel
            v-if="content.topDocuments.length > 0"
            class="border-t border-border md:border-t-0"
          >
            <template #header>
              <PanelHeader title="Documents delivered most" />
            </template>
            <ul data-testid="delivered-documents">
              <li
                v-for="d in content.topDocuments"
                :key="d.sourceId"
                class="border-b border-border/60"
                data-testid="delivered-document"
                :data-source-id="d.sourceId"
              >
                <RouterLink
                  :to="toDocumentConversations(d.sourceId)"
                  class="group grid grid-cols-[minmax(0,1fr)_auto_1rem] items-center gap-3 px-3.5 py-1.5 text-[13px] transition-colors hover:bg-accent/30"
                >
                  <span
                    :class="[
                      'truncate',
                      documentNameClass(
                        documentName(d.sourceTitle, d.sourceId),
                      ),
                    ]"
                    :title="d.sourceId"
                    >{{ documentName(d.sourceTitle, d.sourceId).label }}</span
                  >
                  <span class="font-mono tabular-nums"
                    >{{ d.delivered }}
                    <span class="font-sans text-xs text-muted-foreground"
                      >in {{ d.turns }}
                      {{ d.turns === 1 ? "turn" : "turns" }}</span
                    ></span
                  >
                  <ChevronRight
                    class="size-3.5 text-muted-foreground transition-transform group-hover:translate-x-0.5 group-hover:text-primary"
                    aria-hidden="true"
                  />
                </RouterLink>
              </li>
            </ul>
          </Panel>
        </div>
        <SelectionSteps
          class="border-b border-border"
          :data="selections"
          :note="stepsNote"
          :has-newer="hasNewerSteps"
          :busy="busy"
          @newer="emit('newerSteps')"
          @older="emit('olderSteps')"
        />
        <IssueRows
          v-if="kinds.length > 0"
          :kinds="kinds"
          :affected="issueCounts?.byKind ?? null"
          :affected-partial="issueCounts?.partial ?? []"
          :conversations="issueCounts?.conversations ?? 0"
          :partial="partialIssues"
          :counts-failed="countsFailed === true"
          :link-to="toConversations"
          @retry="emit('retryCounts')"
        />
        <div
          v-if="omissionGroups.length > 0"
          class="border-t border-border px-4 py-2"
        >
          <MissingSignalGroups
            :groups="omissionGroups"
            noun="omission kinds"
            part="omissions"
            testid="group-usage-omissions"
          />
        </div>
      </div>
    </div>
  </div>
</template>
