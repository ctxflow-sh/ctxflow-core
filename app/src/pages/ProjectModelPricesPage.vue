<script setup lang="ts">
/** The model prices of one project. */
import { useTitle } from "@vueuse/core";
import { RouterLink, useRoute } from "vue-router";
import EdgePage from "@/components/app/EdgePage.vue";
import ModelPrices from "@/components/app/ModelPrices.vue";
import ViewError from "@/components/views/ViewError.vue";
import ViewHeader from "@/components/views/ViewHeader.vue";
import { useOrgRole } from "@/composables/useOrgRole";

const id = String(useRoute().params.id);
useTitle("Model prices · ctxflow");

const { failed, load } = useOrgRole();
</script>

<template>
  <EdgePage data-testid="model-prices-page">
    <ViewHeader title="Model prices" testid="model-prices-title">
      <RouterLink
        :to="`/projects/${encodeURIComponent(id)}`"
        class="text-sm text-muted-foreground hover:underline"
        >Back to project</RouterLink
      >
    </ViewHeader>
    <ViewError v-if="failed" class="m-4" what="your role" @retry="load" />
    <ModelPrices :project-id="id" />
  </EdgePage>
</template>
