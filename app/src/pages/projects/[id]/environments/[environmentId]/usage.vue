<script setup lang="ts">
/** Context quality of an environment (route `/usage`): stale and delivered context, issues by kind and trace quality. */
import EdgePage from "@/components/app/EdgePage.vue";
import { useTitle } from "@vueuse/core";
import { computed } from "vue";
import EnvironmentBoundary from "@/components/views/EnvironmentBoundary.vue";
import { useEnvironmentView } from "@/composables/useEnvironmentView";
import { useViewLoading } from "@/composables/useViewLoading";
import { useIssueCounts } from "@/composables/useIssueCounts";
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
useTitle(() => `Context quality · ${env.environmentName.value} · ctxflow`);

const reads = useViewReads("Context quality", env);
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
} = useIssueCounts(reads, env.environmentId, () => ({
  ...env.range.value,
  dateMode: "active" as const,
}));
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
    <EdgePage>
      <RangePicker
        :preset="env.rangePreset.value"
        :range="env.range.value"
        v-bind="loading.picker.value"
        @select="env.setRange"
        @apply="env.setCustomRange"
      />
      <ViewHeader title="Context quality">
        <Badge variant="outline" data-testid="usage-range">{{
          rangeLabel
        }}</Badge>
        <Badge variant="outline" class="max-xl:hidden">All agents</Badge>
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
          class="m-4"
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
          class="flex min-h-0 flex-1 flex-col"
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
    </EdgePage>
  </EnvironmentBoundary>
</template>
