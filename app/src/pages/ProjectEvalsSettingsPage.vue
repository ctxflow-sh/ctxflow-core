<script setup lang="ts">
/** Evaluation settings of one project. Each block is a section of its own, one under the other. */
import { useTitle } from "@vueuse/core";
import { RouterLink, useRoute } from "vue-router";
import AnnotationFields from "@/components/app/AnnotationFields.vue";
import EdgePage from "@/components/app/EdgePage.vue";
import JudgePrompts from "@/components/app/JudgePrompts.vue";
import ModelConnections from "@/components/app/ModelConnections.vue";
import ViewHeader from "@/components/views/ViewHeader.vue";

const id = String(useRoute().params.id);
useTitle("Evals settings · ctxflow");
</script>

<template>
  <EdgePage data-testid="evals-settings-page">
    <ViewHeader title="Evals settings" testid="evals-settings-title">
      <RouterLink
        :to="`/projects/${encodeURIComponent(id)}`"
        class="text-sm text-muted-foreground hover:underline"
        >Back to project</RouterLink
      >
    </ViewHeader>
    <AnnotationFields :key="`fields-${id}`" :project-id="id" />
    <JudgePrompts :key="`judges-${id}`" :project-id="id" />
    <ModelConnections :key="id" :project-id="id" />
  </EdgePage>
</template>
