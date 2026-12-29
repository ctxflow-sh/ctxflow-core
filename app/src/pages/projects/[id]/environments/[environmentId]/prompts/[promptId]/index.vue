<script setup lang="ts">
/** One prompt: write a version, publish one, see what the environment got (route `/prompts/:promptId`). */
import EdgePage from "@/components/app/EdgePage.vue";
import QueryState from "@/components/app/QueryState.vue";
import PromptWorkspace from "@/components/prompts/PromptWorkspace.vue";
import EnvironmentBoundary from "@/components/views/EnvironmentBoundary.vue";
import ViewHeader from "@/components/views/ViewHeader.vue";
import { usePromptPage } from "@/composables/usePromptPage";

const { env, prompt } = usePromptPage();
</script>

<template>
  <EnvironmentBoundary :env="env">
    <EdgePage data-testid="prompt-detail">
      <ViewHeader title="Prompts" />
      <QueryState
        page
        :pending="prompt.isPending.value"
        :error="prompt.data.value ? null : prompt.error.value"
        @retry="prompt.refetch()"
      >
        <PromptWorkspace
          v-if="prompt.data.value"
          :project-id="env.projectId"
          :environment-id="env.environmentId"
          :environment="env.environmentName.value"
          :prompt="prompt.data.value"
        />
      </QueryState>
    </EdgePage>
  </EnvironmentBoundary>
</template>
