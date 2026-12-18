<script setup lang="ts">
/** Index health of an environment: source coverage, ID stability, changes per day and lag. */

import EdgePage from "@/components/app/EdgePage.vue";
import EnvironmentBoundary from "@/components/views/EnvironmentBoundary.vue";
import { useViewReads, useWindowRead } from "@/composables/useWindowRead";
import { useViewLoading } from "@/composables/useViewLoading";
import { useEnvironmentView } from "@/composables/useEnvironmentView";
import { useTitle } from "@vueuse/core";
import type { IndexHealth as IndexHealthData } from "#shared/data-views";
import EnvironmentGate from "@/components/views/EnvironmentGate.vue";
import IndexHealth from "@/components/views/IndexHealth.vue";
import BusyRegion from "@/components/views/BusyRegion.vue";
import IndexSkeleton from "@/components/views/skeletons/IndexSkeleton.vue";
import ViewError from "@/components/views/ViewError.vue";
import RangePicker from "@/components/app/RangePicker.vue";
import ViewHeader from "@/components/views/ViewHeader.vue";
import { getIndexHealthOptions } from "@/generated/api/@tanstack/vue-query.gen";

const env = useEnvironmentView();
useTitle(() => `Index · ${env.environmentName.value} · ctxflow`);

const reads = useViewReads("Index health", env);
const {
  data: health,
  error,
  refresh,
} = useWindowRead<IndexHealthData>(reads, {
  query: () =>
    getIndexHealthOptions({
      path: { environmentId: env.environmentId },
      query: { ...env.range.value },
    }),
});
const loading = useViewLoading(reads);
env.refreshWhenReady(refresh);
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
      <ViewHeader title="Index" />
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
          class="m-4"
          what="the index health"
          @retry="refresh()"
        />
        <IndexSkeleton v-else-if="loading.skeleton.value && !health" />
        <BusyRegion
          v-else-if="health"
          v-bind="loading.region.value"
          class="flex flex-col"
        >
          <IndexHealth :data="health" />
        </BusyRegion>
      </EnvironmentGate>
    </EdgePage>
  </EnvironmentBoundary>
</template>
