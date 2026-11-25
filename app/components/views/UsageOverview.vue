<script setup lang="ts">
/**
 * Usage overview on the card pattern: stale context and context used first, the issues as linked
 * rows, and the trace quality figures. Every count with a list behind it opens Conversations (or
 * Documents) filtered; codes and the "how far to trust it" figures live behind the (i).
 */
import type { RouteLocationRaw } from "vue-router";
import type { IssueCounts } from "#shared/agent-read";
import type { EnvironmentCapabilities } from "#shared/capabilities";
import {
  METRIC_CATALOG,
  type EnvironmentMetrics,
  type MetricId,
  type MetricResult,
} from "#shared/metrics";
import { OMISSION_CATALOG, type OmissionSummary } from "#shared/omissions";
import IssueRows from "@/components/views/IssueRows.vue";
import MissingSignalGroups from "@/components/views/MissingSignalGroups.vue";
import StateCard from "@/components/views/StateCard.vue";
import StoppedSignals from "@/components/views/StoppedSignals.vue";
import UnevaluatedSignals from "@/components/views/UnevaluatedSignals.vue";
import { ISSUE_LIST, type IssueSlug } from "@/lib/issues";
import { formatRatio } from "@/lib/format";
import { groupBySignal, groupedCodes, stoppedSignals } from "@/lib/signals";
import type { StateTone } from "@/lib/state-tone";

const emit = defineEmits<{ retryCounts: [] }>();
const props = defineProps<{
  metrics: EnvironmentMetrics;
  omissions: OmissionSummary;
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
  /** The applied range (ISO 8601 bounds, either may be absent): the links carry it, so the list is the slice the figure counts. */
  range: { from?: string; to?: string };
  /** Documents of the environment: "Context used" links to it. */
  documentsPath: string;
}>();

/** At or above this share a trace-quality figure is ok (green); below it needs attention (amber). */
const OK_FROM = 0.95;

const SHOWN: MetricId[] = [
  "M3",
  "M4",
  "M5",
  "M8",
  "M8_SCORED",
  "M8_COMPLETE",
  "C6",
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
        label: m.label,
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
const stale = computed(() => cardOf("C6"));
const used = computed(() => cardOf("M8"));
const scored = computed(() => byId.value.get("M8_SCORED") ?? null);
const complete = computed(() => byId.value.get("M8_COMPLETE") ?? null);
const QUALITY = [
  { id: "M3", title: "Retrievals with IDs", unit: "calls" },
  { id: "M4", title: "Tool calls linked", unit: "calls" },
  { id: "M5", title: "Turns rebuilt", unit: "turns" },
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
/** An issue kind is not available, shown or folded into a line: the issue total is partial. */
const partialIssues = computed(() =>
  ISSUE_LIST.some(
    (i) =>
      i.actionable &&
      props.omissions.kinds.some(
        (k) => k.kind === i.kind && k.status === "unavailable",
      ),
  ),
);

const measured = (m: MetricResult): boolean =>
  m.status !== "unavailable" && m.numerator !== null && m.denominator !== null;
const unavailableOf = (
  m: MetricResult,
): { reason: string | null } | undefined =>
  measured(m) ? undefined : { reason: m.reason };
const pct = (m: MetricResult): string => formatRatio(m.ratio) ?? "n/a";
/** "12 of 61 chunks": the figure behind a ratio, "n/a" when it was not measured. */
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
  ...(props.range.from === undefined ? {} : { from: props.range.from }),
  ...(props.range.to === undefined ? {} : { to: props.range.to }),
}));
const toConversations = (issue: IssueSlug): RouteLocationRaw => ({
  path: props.conversationsPath,
  query: { issue, ...rangeQuery.value, dateMode: "active" },
});
const toDocuments = computed<RouteLocationRaw>(() => ({
  path: props.documentsPath,
  query: rangeQuery.value,
}));
</script>

<template>
  <div class="flex flex-col gap-4">
    <StoppedSignals :signals="stopped" />
    <UnevaluatedSignals :caps="caps" />
    <div class="grid gap-4 lg:grid-cols-3" data-testid="usage-grid">
      <div class="flex flex-col gap-4 lg:col-span-2">
        <div
          v-if="stale || used"
          class="grid grid-cols-2 gap-3 sm:gap-4"
          data-testid="usage-cards"
        >
          <StateCard
            v-if="stale"
            title="Stale context"
            :value="pct(stale)"
            :tone="(stale.numerator ?? 0) > 0 ? 'attention' : 'ok'"
            :sub="of(stale, 'chunks')"
            :to="measured(stale) ? toConversations('stale') : undefined"
            :ratio="stale.ratio ?? 0"
            :unavailable="unavailableOf(stale)"
            testid="card-stale"
          >
            <template #info>
              <p>
                Chunks whose source had changed or was deleted when the agent
                got them, over chunks with a known source state.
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
              <p class="text-xs text-muted-foreground">
                Code <code class="font-mono">C6</code>, observer level
                <code class="font-mono">N2</code>.
              </p>
            </template>
          </StateCard>
          <StateCard
            v-if="used"
            title="Context used"
            :value="pct(used)"
            tone="neutral"
            :sub="of(used, 'chunks')"
            :to="measured(used) ? toDocuments : undefined"
            :ratio="used.ratio ?? 0"
            :unavailable="unavailableOf(used)"
            testid="card-used"
          >
            <template #info>
              <p>
                Retrieved chunks whose text shows up in the answer. A hint, not
                proof: the method's precision is unknown.
              </p>
              <p class="font-medium">How far to trust it</p>
              <dl
                class="grid grid-cols-[1fr_auto] gap-x-4 gap-y-0.5 text-muted-foreground tabular-nums"
              >
                <dt>Chunks scored</dt>
                <dd data-testid="trust-scored">{{ of(scored, "") }}</dd>
                <dt>Turns fully assessed</dt>
                <dd data-testid="trust-complete">{{ of(complete, "") }}</dd>
                <dt>Scores with no chunk</dt>
                <dd data-testid="trust-unlinked">
                  {{ metrics.unlinkedAssessments?.numerator ?? "n/a" }}
                </dd>
              </dl>
              <p class="text-xs text-muted-foreground">
                Code <code class="font-mono">M8</code>, method
                <code class="font-mono">lexical-overlap-v1</code>.
              </p>
            </template>
          </StateCard>
        </div>
        <MissingSignalGroups
          :groups="metricGroups"
          noun="metrics"
          part="metrics"
          testid="group-usage-metrics"
        />
        <IssueRows
          v-if="kinds.length > 0"
          :kinds="kinds"
          :affected="issueCounts?.byKind ?? null"
          :conversations="issueCounts?.conversations ?? 0"
          :partial="partialIssues"
          :counts-failed="countsFailed === true"
          :link-to="toConversations"
          @retry="emit('retryCounts')"
        />
        <MissingSignalGroups
          :groups="omissionGroups"
          noun="omission kinds"
          part="omissions"
          testid="group-usage-omissions"
        />
      </div>

      <section
        v-if="quality.length > 0"
        class="flex flex-col gap-3"
        data-testid="trace-quality"
      >
        <h2
          class="font-mono text-[11px] tracking-[0.16em] text-muted-foreground uppercase"
        >
          Trace quality
        </h2>
        <StateCard
          v-for="q in quality"
          :key="q.id"
          size="sm"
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
              Code <code class="font-mono">{{ q.id }}</code>. Green from
              {{ OK_FROM * 100 }} %.
            </p>
          </template>
        </StateCard>
      </section>
    </div>
  </div>
</template>
