<script setup lang="ts">
/** Usage overview of an environment: stale and delivered context, issues by kind and trace quality. */
import { useTitle } from "@vueuse/core";
import { computed } from "vue";
import EnvironmentBoundary from "@/components/views/EnvironmentBoundary.vue";
import { useEnvironmentView } from "@/composables/useEnvironmentView";
import { useViewLoading } from "@/composables/useViewLoading";
import { useViewReads, useWindowRead } from "@/composables/useWindowRead";
import { orpc } from "@/lib/orpc";
import EnvironmentGate from "@/components/views/EnvironmentGate.vue";
import UsageOverview from "@/components/views/UsageOverview.vue";
import BusyRegion from "@/components/views/BusyRegion.vue";
import UsageSkeleton from "@/components/views/skeletons/UsageSkeleton.vue";
import ViewError from "@/components/views/ViewError.vue";
import ViewHeader from "@/components/views/ViewHeader.vue";
import RangePicker from "@/components/app/RangePicker.vue";
import { Badge } from "@/components/ui/badge";
import { formatDateTime } from "@/lib/format";

const env = useEnvironmentView();
useTitle(() => `Usage · ${env.environmentName.value} · ctxflow`);

const reads = useViewReads("Usage", env);
const {
  data: metrics,
  error: metricsError,
  refresh: refreshMetrics,
} = useWindowRead(reads, {
  query: () =>
    orpc.envReads.metrics.queryOptions({
      input: { environmentId: env.environmentId, ...env.range.value },
    }),
});
const {
  data: omissions,
  error: omissionsError,
  refresh: refreshOmissions,
} = useWindowRead(reads, {
  query: () =>
    orpc.envActivity.omissions.summary.queryOptions({
      input: { environmentId: env.environmentId, ...env.range.value },
    }),
});

const {
  data: delivered,
  error: deliveredError,
  refresh: refreshDelivered,
} = useWindowRead(reads, {
  query: () =>
    orpc.envReads.data.delivered.queryOptions({
      input: { environmentId: env.environmentId, ...env.range.value },
    }),
});

// Conversations with each issue: the bars of the issue rows. A conversation counts when it has
// activity in the range, the same slice the issue rows open in Conversations.
const {
  data: issueCounts,
  error: countsError,
  refresh: refreshCounts,
} = useWindowRead(reads, {
  query: () =>
    orpc.envActivity.conversations.issueCounts.queryOptions({
      input: {
        environmentId: env.environmentId,
        ...env.range.value,
        dateMode: "active" as const,
      },
    }),
  // The bars fill in when they arrive: the figures do not wait for them.
  secondary: true,
});
const loading = useViewLoading(reads);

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

/** The applied range, as the server answered it. */
const rangeLabel = computed(() => {
  const from = metrics.value?.range.from ?? env.range.value.from;
  const to = metrics.value?.range.to ?? env.range.value.to;
  return `${formatDateTime(from)} to ${formatDateTime(to)}`;
});
</script>

<template>
  <EnvironmentBoundary :env="env">
    <div class="mx-auto max-w-6xl">
      <RangePicker
        :preset="env.rangePreset.value"
        :range="env.range.value"
        v-bind="loading.picker.value"
        @select="env.setRange"
        @apply="env.setCustomRange"
      />
      <ViewHeader title="Usage">
        <Badge variant="outline" data-testid="usage-range">{{
          rangeLabel
        }}</Badge>
        <Badge variant="outline">All agents</Badge>
      </ViewHeader>
      <EnvironmentGate
        :state="env.state.value"
        :loading="loading"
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
        <UsageSkeleton
          v-else-if="
            loading.skeleton.value && !(metrics && omissions && delivered)
          "
        />
        <BusyRegion
          v-else-if="metrics && omissions && delivered"
          v-bind="loading.region.value"
        >
          <UsageOverview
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
        </BusyRegion>
      </EnvironmentGate>
    </div>
  </EnvironmentBoundary>
</template>
