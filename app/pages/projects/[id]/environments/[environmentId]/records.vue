<script setup lang="ts">
/** Records read by the tools of an environment, by data source. */
import type { RecordsRead } from "#shared/data-views";
import EnvironmentGate from "@/components/views/EnvironmentGate.vue";
import RecordsBySource from "@/components/views/RecordsBySource.vue";
import ViewError from "@/components/views/ViewError.vue";
import ViewHeader from "@/components/views/ViewHeader.vue";

const env = await useEnvironmentView();
useHead({ title: () => `Records · ${env.environmentName} · ctxflow` });

const {
  data: records,
  error,
  refresh,
  pager,
  older,
} = await usePagedDataView<RecordsRead>(env, "records");
</script>

<template>
  <div class="mx-auto max-w-6xl">
    <ViewHeader title="Records" />
    <EnvironmentGate
      :state="env.state.value"
      :caps="env.caps.value"
      :keys-href="env.keysHref"
      :keys="env.keys.value"
      @check="env.recheck"
    >
      <ViewError v-if="error" what="the records" @retry="refresh()" />
      <RecordsBySource
        v-else-if="records"
        :data="records"
        :has-newer="pager.hasNewer.value"
        @newer="pager.newer"
        @older="older"
      />
    </EnvironmentGate>
  </div>
</template>
