<script setup lang="ts">
/** Index health of an environment: source coverage, ID stability, changes per day and lag. */
import type { IndexHealth as IndexHealthData } from "#shared/data-views";
import EnvironmentGate from "@/components/views/EnvironmentGate.vue";
import IndexHealth from "@/components/views/IndexHealth.vue";
import ViewError from "@/components/views/ViewError.vue";
import ViewHeader from "@/components/views/ViewHeader.vue";

const env = await useEnvironmentView();
useHead({ title: () => `Index · ${env.environmentName} · ctxflow` });

const {
  data: health,
  error,
  refresh,
} = await useFetch<IndexHealthData>(
  `/api/environments/${encodeURIComponent(env.environmentId)}/data/index-health`,
  { query: env.range },
);
env.refreshWhenReady(refresh);
</script>

<template>
  <div class="mx-auto max-w-6xl">
    <ViewHeader
      :eyebrow="`Observe · ${env.environmentName}`"
      title="Index health"
    />
    <EnvironmentGate
      :state="env.state.value"
      :caps="env.caps.value"
      :keys-href="env.keysHref"
      :keys="env.keys.value"
      @check="env.recheck"
    >
      <ViewError v-if="error" what="the index health" @retry="refresh()" />
      <IndexHealth v-else-if="health" :data="health" />
    </EnvironmentGate>
  </div>
</template>
