<script setup lang="ts">
/**
 * The landing view of an environment, with four tabs: Overview (Health and the load of the range), Latency
 * (`?tab=latency`), Context (`?tab=context`) and Pipelines & data (`?tab=pipelines`). The page owns the reads, the
 * range and what the tabs share; each block fills with its own read and a range change applies to all together. At most
 * one alert: a rejected key, else a silent agent outside Development. Before the first data the gate shows the empty or waiting state instead.
 */
import EdgePage from "@/components/app/EdgePage.vue";
import { useTitle } from "@vueuse/core";
import { computed, reactive, ref } from "vue";
import { useRoute } from "vue-router";
import { useEnvironmentStatus } from "@/composables/useEnvironmentStatus";
import EnvironmentBoundary from "@/components/views/EnvironmentBoundary.vue";
import { useEnvironmentView } from "@/composables/useEnvironmentView";
import { useViewLoading } from "@/composables/useViewLoading";
import { useViewReads, useWindowRead } from "@/composables/useWindowRead";
import AlertLine from "@/components/views/AlertLine.vue";
import EnvironmentGate from "@/components/views/EnvironmentGate.vue";
import BusyRegion from "@/components/views/BusyRegion.vue";
import ContextTab from "@/components/views/ContextTab.vue";
import LatencyTab from "@/components/views/LatencyTab.vue";
import LinkTabs from "@/components/views/LinkTabs.vue";
import OverviewTab from "@/components/views/OverviewTab.vue";
import PipelinesTab from "@/components/views/PipelinesTab.vue";
import { sideTone } from "#shared/environment-status";
import { formatDateTime } from "@/lib/format";
import {
  DEFAULT_LATENCY_LINES,
  type LatencyLineKey,
  type OverviewLatencyMetric,
} from "@/lib/latency-lines";
import {
  changeText,
  cutByRetention,
  daysOf,
  lengthInDays,
  previousWindow,
  type BlockRead,
  type TokenGroupBy,
  type TurnGroupBy,
} from "@/lib/overview";
import RangePicker from "@/components/app/RangePicker.vue";
import { Button } from "@/components/ui/button";
import { RANGE_PRESET_LABEL, presetMs } from "@/lib/range";
import ViewHeader from "@/components/views/ViewHeader.vue";
import {
  getAppCallMetricsOptions,
  getContextMetricsOptions,
  getEnvironmentHealthOptions,
  getIngestMetricsOptions,
  getModelCallMetricsOptions,
  getPipelineMetricsOptions,
  getStaleContextMetricsOptions,
  getToolCallMetricsOptions,
  getTurnMetricsOptions,
  listLedgerEventsOptions,
} from "@/generated/api/@tanstack/vue-query.gen";

// Spans with no signal too (pipeline steps only): the tabs say what is not measured.
const env = useEnvironmentView({ anySpan: true });
useTitle(() => `Overview · ${env.environmentName.value} · ctxflow`);

const route = useRoute();
const tab = computed(() => {
  const asked = route.query.tab;
  return asked === "latency" || asked === "context" || asked === "pipelines"
    ? asked
    : "overview";
});
const tabs = computed(() =>
  [
    { id: "overview", label: "Overview", tab: undefined },
    { id: "latency", label: "Latency", tab: "latency" },
    { id: "context", label: "Context", tab: "context" },
    { id: "pipelines", label: "Pipelines & data", tab: "pipelines" },
  ].map((t) => ({
    id: t.id,
    label: t.label,
    to: { query: { ...route.query, tab: t.tab } },
  })),
);
/** What the latency charts of both tabs draw. */
const lines = ref<LatencyLineKey[]>(DEFAULT_LATENCY_LINES);
/** The choices of the switches of Overview. */
const metric = ref<OverviewLatencyMetric>("turn");
const turnsBy = ref<"total" | TurnGroupBy>("total");
const tokensBy = ref<TokenGroupBy>("model");

const reads = useViewReads("Overview", env, {
  blockwise: true,
  keep: ["tab"],
});
const window = () => ({
  path: { environmentId: env.environmentId },
  query: { ...env.range.value },
});
const healthRead = useWindowRead(reads, {
  query: () => getEnvironmentHealthOptions(window()),
  // The charts of Latency and Context do not wait for Health, which can be slow: Latency shows only its notice of
  // an empty range, and Context fills its tiles when it lands.
  secondary: () => tab.value === "latency" || tab.value === "context",
});
// Each read below is asked only while its tab shows it, so it does not hold back another tab.
const turnsRead = useWindowRead(reads, {
  query: () => getTurnMetricsOptions(window()),
  enabled: () => tab.value === "overview" || tab.value === "latency",
});
const callsRead = useWindowRead(reads, {
  query: () => getModelCallMetricsOptions(window()),
  enabled: () => tab.value === "overview" || tab.value === "latency",
});
// Its own read: the newest items are slower to evaluate than the other figures of the context.
const staleRead = useWindowRead(reads, {
  query: () => getStaleContextMetricsOptions(window()),
  enabled: () => tab.value === "overview" || tab.value === "context",
});
const contextRead = useWindowRead(reads, {
  query: () => getContextMetricsOptions(window()),
  enabled: () => tab.value === "context",
});
const ingestRead = useWindowRead(reads, {
  query: () => getIngestMetricsOptions(window()),
  enabled: () => tab.value === "pipelines",
});
const pipelinesRead = useWindowRead(reads, {
  query: () => getPipelineMetricsOptions(window()),
  enabled: () => tab.value === "pipelines",
});
// Asked for only while a chart or a table shows them.
const toolsRead = useWindowRead(reads, {
  query: () => getToolCallMetricsOptions(window()),
  enabled: () =>
    tab.value === "latency" ||
    (tab.value === "overview" && metric.value === "tool-call"),
});
const appCallsRead = useWindowRead(reads, {
  query: () => getAppCallMetricsOptions(window()),
  enabled: () => tab.value === "latency",
});
// One read per grouping, so that the figures of one never show under the name of the other.
function useCallGroups(by: "agent" | "service") {
  return useWindowRead(reads, {
    query: () =>
      getModelCallMetricsOptions({
        path: { environmentId: env.environmentId },
        query: { ...env.range.value, by },
      }),
    enabled: () => tab.value === "overview" && tokensBy.value === by,
  });
}
const agentCallsRead = useCallGroups("agent");
const serviceCallsRead = useCallGroups("service");
// The newest page of the ledger, for the link to its newest readable event: apart from the figures, a failed read only hides the link.
const { data: ledgerPage } = useWindowRead(reads, {
  query: () =>
    listLedgerEventsOptions({
      path: { environmentId: env.environmentId },
      query: { limit: 1 },
    }),
  secondary: true,
  rangeless: true,
});
// Not `reads.settled`: a read asked for on demand would switch the one below off and on, and so ask it again.
const mainReadsEnded = computed(() =>
  [healthRead, turnsRead, callsRead, staleRead].every(
    (r) => r.status.value === "success" || r.status.value === "error",
  ),
);
// The same length of time before the range, to compare the turns with: asked for after the main reads.
const previousRange = computed(() => previousWindow(env.range.value));
const { data: previous } = useWindowRead(reads, {
  query: () =>
    getTurnMetricsOptions({
      path: { environmentId: env.environmentId },
      query: { ...previousRange.value },
    }),
  secondary: true,
  // Not while Cancel puts a range back: the reads it stops end without the figures of their range.
  enabled: () =>
    tab.value === "overview" && mainReadsEnded.value && !reads.hold.value,
});
// The first event of the newest page: the chain head can be unreadable (hidden trace, purged chain).
const lastEventSeq = computed(() => ledgerPage.value?.events[0]?.seq ?? null);
const loading = useViewLoading(reads);
// Only the reads of the open tab: the others are stale by then and are asked when their tab opens.
const TAB_READS = {
  overview: [turnsRead, callsRead, staleRead],
  latency: [turnsRead, callsRead],
  context: [staleRead, contextRead],
  pipelines: [ingestRead, pipelinesRead],
};
env.refreshWhenReady(healthRead.refresh, () =>
  Promise.all(TAB_READS[tab.value].map((r) => r.refresh())),
);

function blockRead<T>(read: ReturnType<typeof useWindowRead<T>>): BlockRead<T> {
  return reactive({
    data: computed(() => (read.error.value ? undefined : read.data.value)),
    failed: computed(() => read.error.value !== null),
    retry: () => void read.refresh(),
  });
}
const health = blockRead(healthRead);
const turns = blockRead(turnsRead);
const calls = blockRead(callsRead);
const tools = blockRead(toolsRead);
const appCalls = blockRead(appCallsRead);
const callsByAgent = blockRead(agentCallsRead);
const callsByService = blockRead(serviceCallsRead);
const stale = blockRead(staleRead);
const context = blockRead(contextRead);
const ingest = blockRead(ingestRead);
const pipelines = blockRead(pipelinesRead);

/** `+6.2% vs previous 30 d`; null until it is known that the previous period compares. */
const turnsChange = computed(() => {
  const now = turns.data;
  const before = previous.value;
  if (!now || !before) return null;
  const wanted = previousWindow(now.window);
  if (
    Date.parse(before.window.from) !== Date.parse(wanted.from) ||
    !ledgerPage.value ||
    cutByRetention(wanted.from, ledgerPage.value.retentionFrom)
  )
    return null;
  const change = changeText(now.total.turns, before.total.turns);
  return change && `${change} vs previous ${lengthInDays(now.window)} d`;
});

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
const links = computed(() => ({
  range: range.value,
  pathOf: env.pathOf,
  keysHref: env.keysHref,
  lastEventSeq: lastEventSeq.value,
}));

/**
 * The range holds no turn although the environment has data: say when the last one came and offer
 * the range that would show it (30 days, when it is in them).
 */
const emptyRange = computed<{
  last: string;
  label: string;
  offer30d: boolean;
} | null>((before) => {
  const h = health.data;
  if (!h || h.turns > 0 || h.lastTurnAt === null) return null;
  // While the figures of the range before stay on screen, so does the notice about them.
  if (Date.parse(h.range.from) !== Date.parse(env.range.value.from)) {
    return before ?? null;
  }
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

/** The days of the axes of a block with no answer: of the figures on screen, else of the range asked for. */
const axisDays = computed(() =>
  daysOf(
    turns.data?.window ??
      calls.data?.window ??
      stale.data?.window ??
      context.data?.window ??
      health.data?.range ??
      env.range.value,
  ),
);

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
      <ViewHeader title="Overview" />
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
      <LinkTabs
        v-if="env.state.value === 'ready'"
        :tabs="tabs"
        :current="tab"
        label="Overview"
        testid="overview-tabs"
        item-testid="overview-tab-"
        class="shrink-0 border-b border-border px-2 py-0.5"
      />
      <EnvironmentGate
        :state="env.state.value"
        :loading="loading"
        :caps="env.caps.value"
        :keys-href="env.keysHref"
        :keys="env.keys.value"
        @check="env.recheck"
      >
        <BusyRegion v-bind="loading.region.value" class="shrink-0">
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
          <OverviewTab
            v-if="tab === 'overview'"
            v-model:lines="lines"
            v-model:metric="metric"
            v-model:turns-by="turnsBy"
            v-model:tokens-by="tokensBy"
            :health="health"
            :turns="turns"
            :calls="calls"
            :stale="stale"
            :calls-by-agent="callsByAgent"
            :calls-by-service="callsByService"
            :tools="tools"
            :turns-change="turnsChange"
            :links="links"
            :requested-days="axisDays"
            :empty="emptyRange !== null"
            :latency-to="tabs[1]?.to ?? {}"
          />
          <ContextTab
            v-else-if="tab === 'context'"
            :health="health"
            :stale="stale"
            :context="context"
            :range="range"
            :path-of="links.pathOf"
            :requested-days="axisDays"
          />
          <PipelinesTab
            v-else-if="tab === 'pipelines'"
            :health="health"
            :ingest="ingest"
            :pipelines="pipelines"
            :links="links"
            :stopped-signals="status?.stopped.length ?? 0"
            :requested-days="axisDays"
          />
          <LatencyTab
            v-else
            v-model:lines="lines"
            :turns="turns"
            :calls="calls"
            :tools="tools"
            :app-calls="appCalls"
            :app-calls-to="{ path: env.pathOf('app-calls'), query: range }"
            :requested-days="axisDays"
          />
        </BusyRegion>
      </EnvironmentGate>
    </EdgePage>
  </EnvironmentBoundary>
</template>
