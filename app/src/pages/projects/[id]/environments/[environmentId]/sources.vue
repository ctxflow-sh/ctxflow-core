<script setup lang="ts">
import EnvironmentBoundary from "@/components/views/EnvironmentBoundary.vue";
import { useViewReads } from "@/composables/useWindowRead";
/** Source freshness of an environment: each source against the index. */

import { usePagedDataView } from "@/composables/usePagedDataView";
import { useViewLoading } from "@/composables/useViewLoading";
import { useEnvironmentView } from "@/composables/useEnvironmentView";
import { useTitle } from "@vueuse/core";
import type { SourceFreshness as SourceFreshnessData } from "#shared/data-views";
import EnvironmentGate from "@/components/views/EnvironmentGate.vue";
import SourceFreshness from "@/components/views/SourceFreshness.vue";
import BusyRegion from "@/components/views/BusyRegion.vue";
import ListSkeleton from "@/components/views/skeletons/ListSkeleton.vue";
import ViewError from "@/components/views/ViewError.vue";
import RangePicker from "@/components/app/RangePicker.vue";
import { orpc } from "@/lib/orpc";
import ViewHeader from "@/components/views/ViewHeader.vue";

const env = useEnvironmentView();
useTitle(() => `Sources · ${env.environmentName.value} · ctxflow`);

const reads = useViewReads("Sources", env);
const {
  data: sources,
  error,
  refresh,
  pager,
  older,
} = usePagedDataView<SourceFreshnessData>(reads, env, (input) =>
  orpc.envReads.data.sources.queryOptions({ input }),
);
const loading = useViewLoading(reads);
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
      <ViewHeader title="Sources" />
      <EnvironmentGate
        :state="env.state.value"
        :loading="loading"
        :caps="env.caps.value"
        :keys-href="env.keysHref"
        :keys="env.keys.value"
        @check="env.recheck"
      >
        <ViewError v-if="error" what="the sources" @retry="refresh()" />
        <ListSkeleton v-else-if="loading.skeleton.value && !sources" />
        <BusyRegion v-else-if="sources" v-bind="loading.region.value">
          <SourceFreshness
            :data="sources"
            :has-newer="pager.hasNewer.value"
            :busy="loading.busy.value"
            @newer="pager.newer"
            @older="older"
          />
        </BusyRegion>
      </EnvironmentGate>
    </div>
  </EnvironmentBoundary>
</template>
