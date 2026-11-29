<script setup lang="ts">
/** Usage overview of an environment: stale and delivered context, issues by kind and trace quality. */
import type { IssueCounts } from "#shared/agent-read";
import type { Delivered } from "#shared/data-views";
import type { EnvironmentMetrics } from "#shared/metrics";
import type { OmissionSummary } from "#shared/omissions";
import EnvironmentGate from "@/components/views/EnvironmentGate.vue";
import UsageOverview from "@/components/views/UsageOverview.vue";
import ViewError from "@/components/views/ViewError.vue";
import ViewHeader from "@/components/views/ViewHeader.vue";
import RangePicker from "@/components/app/RangePicker.vue";
import { Badge } from "@/components/ui/badge";
import { formatDateTime } from "@/lib/format";

const env = await useEnvironmentView();
useHead({ title: () => `Usage · ${env.environmentName} · ctxflow` });

const eid = encodeURIComponent(env.environmentId);
const {
  data: metrics,
  error: metricsError,
  refresh: refreshMetrics,
} = await useFetch<EnvironmentMetrics>(`/api/environments/${eid}/metrics`, {
  query: env.range,
});
const {
  data: omissions,
  error: omissionsError,
  refresh: refreshOmissions,
} = await useFetch<OmissionSummary>(
  `/api/environments/${eid}/omissions/summary`,
  { query: env.range },
);

const {
  data: delivered,
  error: deliveredError,
  refresh: refreshDelivered,
} = await useFetch<Delivered>(`/api/environments/${eid}/data/delivered`, {
  query: env.range,
});

// Conversations with each issue: the bars of the issue rows. A conversation counts when it has
// activity in the range, the same slice the issue rows open in Conversations.
const {
  data: issueCounts,
  error: countsError,
  refresh: refreshCounts,
} = await useFetch<IssueCounts>(
  `/api/environments/${eid}/conversations/issue-counts`,
  { query: computed(() => ({ ...env.range.value, dateMode: "active" })) },
);

env.refreshWhenReady(
  refreshMetrics,
  refreshOmissions,
  refreshDelivered,
  refreshCounts,
);
async function retry(): Promise<void> {
  await Promise.all([
    refreshMetrics(),
    refreshOmissions(),
    refreshDelivered(),
    refreshCounts(),
  ]);
}

/** The applied range: the bounds the query gave, else "All time". */
const rangeLabel = computed(() => {
  const r = metrics.value?.range;
  if (!r || (r.from === null && r.to === null)) return "All time";
  const from = r.from === null ? "start" : formatDateTime(r.from);
  const to = r.to === null ? "now" : formatDateTime(r.to);
  return `${from} to ${to}`;
});
</script>

<template>
  <div class="mx-auto max-w-6xl">
    <RangePicker :preset="env.rangePreset.value" @select="env.setRange" />
    <ViewHeader title="Usage">
      <Badge variant="outline" data-testid="usage-range">{{
        rangeLabel
      }}</Badge>
      <Badge variant="outline">All agents</Badge>
    </ViewHeader>
    <EnvironmentGate
      :state="env.state.value"
      :caps="env.caps.value"
      :keys-href="env.keysHref"
      :keys="env.keys.value"
      @check="env.recheck"
    >
      <ViewError
        v-if="metricsError || omissionsError || deliveredError"
        what="the usage figures"
        @retry="retry"
      />
      <UsageOverview
        v-else-if="metrics && omissions && delivered"
        :metrics="metrics"
        :omissions="omissions"
        :delivered="delivered"
        :caps="env.caps.value"
        :issue-counts="issueCounts ?? null"
        :counts-failed="countsError !== undefined && countsError !== null"
        :range="env.range.value"
        :conversations-path="env.pathOf('conversations')"
        :documents-path="env.pathOf('documents')"
        @retry-counts="refreshCounts()"
      />
    </EnvironmentGate>
  </div>
</template>
