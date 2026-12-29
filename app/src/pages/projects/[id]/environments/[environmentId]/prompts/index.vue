<script setup lang="ts">
/** The prompts of the project and what each one has live in this environment (route `/prompts`). */
import { Plus } from "@lucide/vue";
import { useQuery } from "@tanstack/vue-query";
import { useTitle } from "@vueuse/core";
import { computed, ref } from "vue";
import { RouterLink, useRoute, useRouter } from "vue-router";
import EdgePage from "@/components/app/EdgePage.vue";
import PromptCreateDialog from "@/components/prompts/PromptCreateDialog.vue";
import EnvironmentBoundary from "@/components/views/EnvironmentBoundary.vue";
import PanelEmpty from "@/components/views/PanelEmpty.vue";
import Toolbar from "@/components/views/Toolbar.vue";
import ViewError from "@/components/views/ViewError.vue";
import ViewHeader from "@/components/views/ViewHeader.vue";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Label } from "@/components/ui/label";
import { Skeleton } from "@/components/ui/skeleton";
import { Switch } from "@/components/ui/switch";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { useEnvironmentView } from "@/composables/useEnvironmentView";
import { usePromptRights } from "@/composables/usePromptRights";
import { formatDateTime } from "@/lib/format";
import { showNotice } from "@/lib/notice";
import { liveIn, newestIsNotLive, variantsText } from "@/lib/prompts";
import {
  CARD_BODY,
  CARD_CELL,
  CARD_HEAD,
  CARD_LABELLED,
  CARD_ROW,
  CARD_TABLE,
} from "@/lib/table-cards";
import { listPromptsOptions } from "@/generated/api/@tanstack/vue-query.gen";
import type { PromptsPromptBody as Prompt } from "@/generated/api/types.gen";

const env = useEnvironmentView();
useTitle(() => `Prompts · ${env.environmentName.value} · ctxflow`);
const route = useRoute();
const router = useRouter();
const { canCreate, createReason } = usePromptRights();

const prompts = useQuery({
  ...listPromptsOptions({
    path: { projectId: env.projectId },
    query: { includeArchived: true },
  }),
  refetchOnMount: "always",
});
const showArchived = ref(false);
const anyArchived = computed(
  () => prompts.data.value?.some((p) => p.archivedAt !== null) ?? false,
);
const rows = computed(() =>
  (prompts.data.value ?? [])
    .filter((p) => showArchived.value || p.archivedAt === null)
    .map((prompt) => ({ prompt, live: liveIn(prompt, env.environmentId) })),
);

const pathOfPrompt = (prompt: Prompt): string =>
  env.pathOf(`prompts/${encodeURIComponent(prompt.id)}`);

const createOpen = ref(false);
async function created(prompt: Prompt): Promise<void> {
  const path = pathOfPrompt(prompt);
  showNotice({
    title: `Prompt "${prompt.name}" created.`,
    detail: "Version 1 is saved. Publish it to send it to your apps.",
    testid: "prompt-created-notice",
  });
  await router.push({ path, query: route.query });
}
</script>

<template>
  <EnvironmentBoundary :env="env">
    <EdgePage data-testid="prompts-list">
      <ViewHeader title="Prompts" />
      <Toolbar>
        <template v-if="anyArchived" #leading>
          <Switch
            id="prompts-archived"
            v-model="showArchived"
            data-testid="prompts-show-archived"
          />
          <Label for="prompts-archived" class="text-sm font-normal"
            >Show archived</Label
          >
        </template>
        <template #trailing>
          <Button
            size="sm"
            :disabled="!canCreate"
            :aria-describedby="createReason ? 'prompts-reason' : undefined"
            data-testid="prompt-create"
            @click="createOpen = true"
            ><Plus />New prompt</Button
          >
        </template>
      </Toolbar>
      <p
        v-if="createReason"
        id="prompts-reason"
        class="border-b border-border px-4 py-2 text-sm text-muted-foreground"
        data-testid="prompts-reason"
      >
        {{ createReason }}
      </p>

      <ViewError
        v-if="prompts.isError.value && prompts.data.value === undefined"
        class="m-4"
        what="the prompts"
        @retry="prompts.refetch()"
      />
      <div
        v-else-if="prompts.data.value === undefined"
        class="flex flex-col gap-2 p-4"
        aria-busy="true"
        data-testid="prompts-loading"
      >
        <Skeleton class="h-10 w-full" />
        <Skeleton class="h-10 w-full" />
      </div>
      <PanelEmpty v-else-if="rows.length === 0" data-testid="prompts-empty">
        <template v-if="anyArchived">Every prompt is archived.</template>
        <template v-else>
          No prompts yet. A prompt keeps its versions here, and your app gets
          the one you publish.
        </template>
      </PanelEmpty>
      <Table v-else :class="CARD_TABLE">
        <TableHeader :class="CARD_HEAD">
          <TableRow>
            <TableHead class="pl-4">Prompt</TableHead>
            <TableHead>Live in {{ env.environmentName.value }}</TableHead>
            <TableHead>Newest version</TableHead>
            <TableHead>Last published</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody :class="CARD_BODY">
          <TableRow
            v-for="{ prompt, live } in rows"
            :key="prompt.id"
            :class="CARD_ROW"
            class="align-top"
            data-testid="prompt-row"
            :data-prompt="prompt.name"
          >
            <TableCell
              :class="CARD_CELL"
              class="pl-4 whitespace-normal max-md:col-span-2"
            >
              <RouterLink
                :to="pathOfPrompt(prompt)"
                class="rounded-sm font-medium [overflow-wrap:anywhere] text-primary underline-offset-4 outline-none hover:underline focus-visible:ring-3 focus-visible:ring-ring/50"
                data-testid="prompt-link"
                >{{ prompt.name }}</RouterLink
              >
              <Badge
                v-if="prompt.archivedAt !== null"
                variant="outline"
                class="ml-2"
                >Archived</Badge
              >
              <span
                v-if="prompt.description"
                class="block text-xs [overflow-wrap:anywhere] text-muted-foreground"
                >{{ prompt.description }}</span
              >
            </TableCell>
            <TableCell
              :class="[CARD_CELL, CARD_LABELLED]"
              class="max-md:col-span-2"
              :data-label="`Live in ${env.environmentName.value}`"
              data-testid="prompt-live"
            >
              <template v-if="live">
                <Badge
                  v-if="live.variants.length > 1"
                  variant="outline"
                  class="mr-1.5"
                  >Split</Badge
                >{{ variantsText(live.variants) }}
              </template>
              <span v-else class="text-muted-foreground"
                >Nothing published</span
              >
            </TableCell>
            <TableCell
              :class="[CARD_CELL, CARD_LABELLED]"
              class="tabular-nums max-md:col-span-2"
              data-label="Newest version"
              data-testid="prompt-latest"
            >
              v{{ prompt.latestVersion }}
              <Badge
                v-if="newestIsNotLive(prompt, live)"
                variant="outline"
                class="ml-1 border-warning text-warning"
                >Not live</Badge
              >
            </TableCell>
            <TableCell
              :class="[CARD_CELL, CARD_LABELLED]"
              class="tabular-nums max-md:col-span-2"
              data-label="Last published"
              >{{ live ? formatDateTime(live.publishedAt) : "–" }}</TableCell
            >
          </TableRow>
        </TableBody>
      </Table>

      <PromptCreateDialog
        v-model:open="createOpen"
        :project-id="env.projectId"
        @created="created"
      />
    </EdgePage>
  </EnvironmentBoundary>
</template>
