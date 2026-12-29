<script setup lang="ts">
/**
 * Ingest keys on the credentials page: they are managed per environment, so this section picks a
 * project and links to the keys of that project.
 */
import { useQuery } from "@tanstack/vue-query";
import { computed, ref } from "vue";
import { RouterLink } from "vue-router";
import DescribedPanel from "@/components/app/DescribedPanel.vue";
import QueryState from "@/components/app/QueryState.vue";
import { Label } from "@/components/ui/label";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
import { listProjectsOptions } from "@/generated/api/@tanstack/vue-query.gen";

const projectsQuery = useQuery(listProjectsOptions());
const projects = computed(() => projectsQuery.data.value ?? []);
const picked = ref<string | null>(null);
/** The project picked, else the first one. */
const projectId = computed(() => picked.value ?? projects.value[0]?.id ?? null);
</script>

<template>
  <DescribedPanel
    title="Ingest keys"
    :border="['r', 'b']"
    data-testid="ingest-keys"
  >
    <template #description>
      Send data to one environment and download its live prompts. Managed per
      environment.
    </template>
    <QueryState
      :pending="projectsQuery.isPending.value"
      :error="projectsQuery.error.value"
      @retry="projectsQuery.refetch()"
    >
      <template #loading>
        <div
          class="flex flex-col gap-2 px-3.5 py-3"
          data-testid="ingest-keys-loading"
          aria-busy="true"
        >
          <span class="sr-only">Loading…</span>
          <Skeleton class="h-14 w-full" />
        </div>
      </template>
      <div
        class="flex flex-wrap items-center justify-between gap-3 px-3.5 py-3"
      >
        <p
          v-if="projectId === null"
          class="text-sm text-muted-foreground"
          data-testid="credentials-ingest-none"
        >
          No projects yet. Create a project to get ingest keys.
        </p>
        <template v-else>
          <div class="flex items-center gap-2">
            <Label for="credentials-ingest-project">Project</Label>
            <Select
              :model-value="projectId"
              @update:model-value="
                (v) => (picked = typeof v === 'string' ? v : null)
              "
            >
              <SelectTrigger
                id="credentials-ingest-project"
                class="w-56"
                data-testid="credentials-ingest-project"
              >
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem v-for="p in projects" :key="p.id" :value="p.id">{{
                  p.name
                }}</SelectItem>
              </SelectContent>
            </Select>
          </div>
          <RouterLink
            :to="{
              path: `/projects/${encodeURIComponent(projectId)}`,
              hash: '#api-keys',
            }"
            class="text-sm text-primary underline-offset-4 hover:underline"
            data-testid="credentials-ingest-link"
            >Manage ingest keys →</RouterLink
          >
        </template>
      </div>
    </QueryState>
  </DescribedPanel>
</template>
