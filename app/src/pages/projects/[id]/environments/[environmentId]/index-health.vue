<script setup lang="ts">
/** Index health of an environment: source coverage, ID stability, changes per day and lag. */

import { useViewReads, useWindowRead } from "@/composables/useWindowRead";
import { useViewLoading } from "@/composables/useViewLoading";
import { useEnvironmentView } from "@/composables/useEnvironmentView";
import { useTitle } from "@vueuse/core";
import EnvironmentViewPage from "@/components/views/EnvironmentViewPage.vue";
import IndexHealth from "@/components/views/IndexHealth.vue";
import BusyRegion from "@/components/views/BusyRegion.vue";
import IndexSkeleton from "@/components/views/skeletons/IndexSkeleton.vue";
import ViewError from "@/components/views/ViewError.vue";
import { getIndexHealthOptions } from "@/generated/api/@tanstack/vue-query.gen";

const env = useEnvironmentView();
useTitle(() => `Index · ${env.environmentName.value} · ctxflow`);

const reads = useViewReads("Index health", env);
const {
  data: health,
  error,
  refresh,
} = useWindowRead(reads, {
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
  <EnvironmentViewPage :env="env" :loading="loading" title="Index">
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
  </EnvironmentViewPage>
</template>
