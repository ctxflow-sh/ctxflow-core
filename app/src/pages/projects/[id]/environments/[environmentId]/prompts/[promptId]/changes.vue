<script setup lang="ts">
/** The changes between two versions of a prompt (route `/prompts/:promptId/changes`). */
import EdgePage from "@/components/app/EdgePage.vue";
import QueryState from "@/components/app/QueryState.vue";
import PromptChanges from "@/components/prompts/PromptChanges.vue";
import EnvironmentBoundary from "@/components/views/EnvironmentBoundary.vue";
import ViewHeader from "@/components/views/ViewHeader.vue";
import { usePromptPage } from "@/composables/usePromptPage";

const { env, prompt } = usePromptPage();
</script>

<template>
  <EnvironmentBoundary :env="env">
    <EdgePage data-testid="prompt-changes">
      <ViewHeader title="Prompts" />
      <QueryState
        page
        :pending="prompt.isPending.value"
        :error="prompt.data.value ? null : prompt.error.value"
        @retry="prompt.refetch()"
      >
        <PromptChanges
          v-if="prompt.data.value"
          :project-id="env.projectId"
          :environment-id="env.environmentId"
          :prompt="prompt.data.value"
        />
      </QueryState>
    </EdgePage>
  </EnvironmentBoundary>
</template>
