<script setup lang="ts">
import EdgePage from "@/components/app/EdgePage.vue";
import EnvironmentBoundary from "@/components/views/EnvironmentBoundary.vue";
import { useViewReads } from "@/composables/useWindowRead";
/** Source freshness of an environment: each source against the index. */

import { usePagedDataView } from "@/composables/usePagedDataView";
import { useViewLoading } from "@/composables/useViewLoading";
import { useEnvironmentView } from "@/composables/useEnvironmentView";
import { useTitle } from "@vueuse/core";
import EnvironmentGate from "@/components/views/EnvironmentGate.vue";
import SourceFreshness from "@/components/views/SourceFreshness.vue";
import BusyRegion from "@/components/views/BusyRegion.vue";
import ListSkeleton from "@/components/views/skeletons/ListSkeleton.vue";
import ViewError from "@/components/views/ViewError.vue";
import RangePicker from "@/components/app/RangePicker.vue";
import ViewHeader from "@/components/views/ViewHeader.vue";
import { getSourceFreshnessOptions } from "@/generated/api/@tanstack/vue-query.gen";

const env = useEnvironmentView();
useTitle(() => `Sources · ${env.environmentName.value} · ctxflow`);

const reads = useViewReads("Sources", env);
const {
  data: sources,
  error,
  refresh,
  pager,
  older,
} = usePagedDataView(reads, env, (input) =>
  getSourceFreshnessOptions({
    path: { environmentId: input.environmentId },
    query: { from: input.from, to: input.to, cursor: input.cursor },
  }),
);
const loading = useViewLoading(reads);
</script>

<template>
  <EnvironmentBoundary :env="env">
    <EdgePage workspace>
      <RangePicker
        :preset="env.rangePreset.value"
        :range="env.range.value"
        v-bind="loading.picker.value"
        @select="env.setRange"
        @apply="env.setCustomRange"
      />
      <ViewHeader title="Sources" />
      <EnvironmentGate
        :state="env.state.value"
        :loading="loading"
        :caps="env.caps.value"
        :keys-href="env.keysHref"
        :keys="env.keys.value"
        @check="env.recheck"
      >
        <ViewError
          v-if="error"
          class="m-3"
          what="the sources"
          @retry="refresh()"
        />
        <ListSkeleton
          v-else-if="loading.skeleton.value && !sources"
          class="p-3"
        />
        <BusyRegion
          v-else-if="sources"
          class="flex min-h-0 flex-1 flex-col"
          v-bind="loading.region.value"
        >
          <SourceFreshness
            :data="sources"
            :has-newer="pager.hasNewer.value"
            :busy="loading.busy.value"
            @newer="pager.newer"
            @older="older"
          />
        </BusyRegion>
      </EnvironmentGate>
    </EdgePage>
  </EnvironmentBoundary>
</template>
