<script setup lang="ts">
/** Source freshness of an environment: each source against the index. */
import type { SourceFreshness as SourceFreshnessData } from "#shared/data-views";
import EnvironmentGate from "@/components/views/EnvironmentGate.vue";
import SourceFreshness from "@/components/views/SourceFreshness.vue";
import ViewError from "@/components/views/ViewError.vue";
import RangePicker from "@/components/app/RangePicker.vue";
import ViewHeader from "@/components/views/ViewHeader.vue";

const env = await useEnvironmentView();
useHead({ title: () => `Sources · ${env.environmentName} · ctxflow` });

const pager = useKeysetPager();
const {
  data: sources,
  error,
  refresh,
} = await useFetch<SourceFreshnessData>(
  `/api/environments/${encodeURIComponent(env.environmentId)}/data/sources`,
  {
    query: computed(() => ({ ...env.range.value, cursor: pager.cursor.value })),
  },
);
// A new range starts again from the first page.
watch(env.rangeKey, () => pager.reset());
env.refreshWhenReady(refresh);

function older(): void {
  const next = sources.value?.nextCursor;
  if (next) pager.older(next);
}
</script>

<template>
  <div class="mx-auto max-w-6xl">
    <RangePicker
      :preset="env.rangePreset.value"
      :range="env.range.value"
      @select="env.setRange"
      @apply="env.setCustomRange"
    />
    <ViewHeader title="Sources" />
    <EnvironmentGate
      :state="env.state.value"
      :caps="env.caps.value"
      :keys-href="env.keysHref"
      :keys="env.keys.value"
      @check="env.recheck"
    >
      <ViewError v-if="error" what="the sources" @retry="refresh()" />
      <SourceFreshness
        v-else-if="sources"
        :data="sources"
        :has-newer="pager.hasNewer.value"
        @newer="pager.newer"
        @older="older"
      />
    </EnvironmentGate>
  </div>
</template>
