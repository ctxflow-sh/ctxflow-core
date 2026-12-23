<script setup lang="ts">
/** Evaluation settings of one project, one tab per block, each at its own address. */
import { useTitle } from "@vueuse/core";
import { computed } from "vue";
import { RouterLink, useRoute } from "vue-router";
import AnnotationFields from "@/components/app/AnnotationFields.vue";
import EdgePage from "@/components/app/EdgePage.vue";
import JudgePrompts from "@/components/app/JudgePrompts.vue";
import ModelConnections from "@/components/app/ModelConnections.vue";
import LinkTabs from "@/components/views/LinkTabs.vue";
import Toolbar from "@/components/views/Toolbar.vue";
import ViewError from "@/components/views/ViewError.vue";
import ViewHeader from "@/components/views/ViewHeader.vue";
import { useOrgRole } from "@/composables/useOrgRole";
import { EVALS_SETTINGS_TABS, evalsSettingsPath } from "@/lib/evals";

const route = useRoute();
const id = String(route.params.id);
useTitle("Evals settings · ctxflow");

const { can, failed, load } = useOrgRole();
// Without the role every tab is listed, to read: the server enforces what each may do.
const tabs = computed(() =>
  EVALS_SETTINGS_TABS.filter((t) => failed.value || can(t.permission)).map(
    (t) => ({
      ...t,
      to: evalsSettingsPath(id, t.id),
    }),
  ),
);
/** The tab of the address; the first one the role has when it names none, or one the role does not have. */
const current = computed(
  () =>
    (tabs.value.find((t) => t.id === route.params.tab) ?? tabs.value[0])?.id,
);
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
    <Toolbar>
      <template #leading>
        <LinkTabs
          :tabs="tabs"
          :current="current ?? ''"
          label="Evals settings"
          testid="evals-settings-tabs"
          item-testid="evals-settings-tab-"
        />
      </template>
    </Toolbar>
    <ViewError v-if="failed" class="m-4" what="your role" @retry="load" />
    <AnnotationFields v-if="current === 'fields'" :project-id="id" />
    <JudgePrompts v-else-if="current === 'judge-prompts'" :project-id="id" />
    <ModelConnections
      v-else-if="current === 'model-connections'"
      :project-id="id"
    />
  </EdgePage>
</template>
