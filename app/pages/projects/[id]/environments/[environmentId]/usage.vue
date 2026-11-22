<script setup lang="ts">
/** Usage overview of an environment: metrics M3, M4, M5, M8 and omissions by kind. */
import type { EnvironmentMetrics } from "#shared/metrics";
import type { OmissionSummary } from "#shared/omissions";
import EnvironmentGate from "@/components/views/EnvironmentGate.vue";
import UsageOverview from "@/components/views/UsageOverview.vue";
import ViewHeader from "@/components/views/ViewHeader.vue";
import { Badge } from "@/components/ui/badge";
import { formatDateTime } from "@/lib/format";

const env = await useEnvironmentView();
useHead({ title: () => `Usage · ${env.environmentName} · ctxflow` });

const eid = encodeURIComponent(env.environmentId);
const { data: metrics } = await useFetch<EnvironmentMetrics>(
  `/api/environments/${eid}/metrics`,
  { query: env.range },
);
const { data: omissions } = await useFetch<OmissionSummary>(
  `/api/environments/${eid}/omissions/summary`,
  { query: env.range },
);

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
    <ViewHeader
      :eyebrow="`Observe · ${env.environmentName}`"
      title="Usage"
      description="How much of what the agent did and retrieved is accounted for. Every figure is a count over a count."
    >
      <Badge variant="outline" data-testid="usage-range">{{
        rangeLabel
      }}</Badge>
      <Badge variant="outline">All agents</Badge>
    </ViewHeader>
    <EnvironmentGate
      :state="env.state.value"
      :caps="env.caps.value"
      :keys-href="env.keysHref"
      @check="env.recheck"
    >
      <UsageOverview
        v-if="metrics && omissions"
        :metrics="metrics"
        :omissions="omissions"
      />
    </EnvironmentGate>
  </div>
</template>
