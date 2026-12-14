<script setup lang="ts">
/** Index health of an environment: source coverage, ID stability, changes per day and lag. */

import EnvironmentBoundary from "@/components/views/EnvironmentBoundary.vue";
import { useViewReads, useWindowRead } from "@/composables/useWindowRead";
import { useViewLoading } from "@/composables/useViewLoading";
import { useEnvironmentView } from "@/composables/useEnvironmentView";
import { useTitle } from "@vueuse/core";
import type { IndexHealth as IndexHealthData } from "#shared/data-views";
import EnvironmentGate from "@/components/views/EnvironmentGate.vue";
import IndexHealth from "@/components/views/IndexHealth.vue";
import BusyRegion from "@/components/views/BusyRegion.vue";
import ListSkeleton from "@/components/views/skeletons/ListSkeleton.vue";
import ViewError from "@/components/views/ViewError.vue";
import RangePicker from "@/components/app/RangePicker.vue";
import { orpc } from "@/lib/orpc";
import ViewHeader from "@/components/views/ViewHeader.vue";

const env = useEnvironmentView();
useTitle(() => `Index · ${env.environmentName.value} · ctxflow`);

const reads = useViewReads("Index health", env);
const {
  data: health,
  error,
  refresh,
} = useWindowRead<IndexHealthData>(reads, {
  query: () =>
    orpc.envReads.data.indexHealth.queryOptions({
      input: { environmentId: env.environmentId, ...env.range.value },
    }),
});
const loading = useViewLoading(reads);
env.refreshWhenReady(refresh);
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
      <ViewHeader title="Index" />
      <EnvironmentGate
        :state="env.state.value"
        :loading="loading"
        :caps="env.caps.value"
        :keys-href="env.keysHref"
        :keys="env.keys.value"
        @check="env.recheck"
      >
        <ViewError v-if="error" what="the index health" @retry="refresh()" />
        <ListSkeleton v-else-if="loading.skeleton.value && !health" :rows="4" />
        <BusyRegion v-else-if="health" v-bind="loading.region.value">
          <IndexHealth :data="health" />
        </BusyRegion>
      </EnvironmentGate>
    </div>
  </EnvironmentBoundary>
</template>
