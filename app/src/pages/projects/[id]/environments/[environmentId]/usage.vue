<script setup lang="ts">
/** Context quality of an environment (route `/usage`): stale, delivered and discarded context, issues by kind and trace quality. */
import EdgePage from "@/components/app/EdgePage.vue";
import { useTitle } from "@vueuse/core";
import EnvironmentBoundary from "@/components/views/EnvironmentBoundary.vue";
import { useEnvironmentView } from "@/composables/useEnvironmentView";
import { useViewLoading } from "@/composables/useViewLoading";
import { useIssueCounts } from "@/composables/useIssueCounts";
import { useViewReads, useWindowRead } from "@/composables/useWindowRead";
import { useKeysetPager } from "@/composables/useKeysetPager";
import { computed, watch } from "vue";
import EnvironmentGate from "@/components/views/EnvironmentGate.vue";
import UsageOverview from "@/components/views/UsageOverview.vue";
import BusyRegion from "@/components/views/BusyRegion.vue";
import UsageSkeleton from "@/components/views/skeletons/UsageSkeleton.vue";
import ViewError from "@/components/views/ViewError.vue";
import ViewHeader from "@/components/views/ViewHeader.vue";
import RangePicker from "@/components/app/RangePicker.vue";
import { Badge } from "@/components/ui/badge";
import {
  getDeliveredContextOptions,
  getEnvironmentMetricsOptions,
  getOmissionSummaryOptions,
  getSelectionStepsOptions,
} from "@/generated/api/@tanstack/vue-query.gen";

const env = useEnvironmentView();
useTitle(() => `Context quality · ${env.environmentName.value} · ctxflow`);

const reads = useViewReads("Context quality", env);
const {
  data: metrics,
  error: metricsError,
  refresh: refreshMetrics,
} = useWindowRead(reads, {
  query: () =>
    getEnvironmentMetricsOptions({
      path: { environmentId: env.environmentId },
      query: { ...env.range.value },
    }),
});
const {
  data: omissions,
  error: omissionsError,
  refresh: refreshOmissions,
} = useWindowRead(reads, {
  query: () =>
    getOmissionSummaryOptions({
      path: { environmentId: env.environmentId },
      query: { ...env.range.value },
    }),
});

const {
  data: delivered,
  error: deliveredError,
  refresh: refreshDelivered,
} = useWindowRead(reads, {
  query: () =>
    getDeliveredContextOptions({
      path: { environmentId: env.environmentId },
      query: { ...env.range.value },
    }),
});

const stepsPager = useKeysetPager();
const {
  data: selections,
  error: selectionsError,
  refresh: refreshSelections,
} = useWindowRead(reads, {
  query: () =>
    getSelectionStepsOptions({
      path: { environmentId: env.environmentId },
      query: { cursor: stepsPager.cursor.value, ...env.callWindow.value },
    }),
});
reads.restorePoint(stepsPager.snapshot, stepsPager.restore);
// The steps are read over at most 30 days; the other figures of the page cover the whole range.
const stepsNote = computed(() => env.windowNote("this panel shows"));
/** A new range starts the steps from their first page. */
watch(env.rangeKey, () => {
  if (!env.restoring.value) stepsPager.reset();
});
function olderSteps(): void {
  const next = selections.value?.result.value?.nextCursor;
  if (next) stepsPager.older(next);
}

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
  refreshSelections,
  refreshCounts,
);
async function retry(): Promise<void> {
  await Promise.all([
    refreshMetrics(),
    refreshOmissions(),
    refreshDelivered(),
    refreshSelections(),
    refreshCounts(),
  ]);
}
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
          v-if="
            metricsError || omissionsError || deliveredError || selectionsError
          "
          class="m-4"
          what="the usage figures"
          @retry="retry"
        />
        <UsageSkeleton
          v-else-if="
            loading.skeleton.value &&
            !(metrics && omissions && delivered && selections)
          "
        />
        <BusyRegion
          v-else-if="metrics && omissions && delivered && selections"
          v-bind="loading.region.value"
          class="flex flex-col"
        >
          <UsageOverview
            :metrics="metrics"
            :omissions="omissions"
            :delivered="delivered"
            :selections="selections"
            :steps-note="stepsNote"
            :has-newer-steps="stepsPager.hasNewer.value"
            :busy="loading.busy.value"
            :caps="env.caps.value"
            :issue-counts="issueCounts ?? null"
            :counts-failed="countsError !== undefined && countsError !== null"
            :range="env.range.value"
            :conversations-path="env.pathOf('conversations')"
            :documents-path="env.pathOf('documents')"
            @newer-steps="stepsPager.newer()"
            @older-steps="olderSteps"
            @retry-counts="refreshCounts()"
          />
        </BusyRegion>
      </EnvironmentGate>
    </EdgePage>
  </EnvironmentBoundary>
</template>
