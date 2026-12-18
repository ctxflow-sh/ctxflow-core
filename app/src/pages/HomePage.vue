<script setup lang="ts">
/**
 * Landing of a signed-in user. It goes to an environment's Health: the last one viewed (the cookie
 * of `useActiveEnvironment`) when it still exists, else the only one the user can see, else the
 * one that received data most recently (newest `lastEventAt` of either side of its status) among all of them. With none
 * of these (no environment has data yet) it lists the projects and the guides.
 */
import { useQuery, useQueryClient } from "@tanstack/vue-query";
import { useTitle } from "@vueuse/core";
import { ref } from "vue";
import { RouterLink, useRouter } from "vue-router";
import QueryState from "@/components/app/QueryState.vue";
import CtxflowLogo from "@/components/brand/CtxflowLogo.vue";
import { Button } from "@/components/ui/button";
import { useActiveEnvironment } from "@/composables/useActiveEnvironment";
import { environmentPath } from "@/lib/nav";
import { DOCS_HREF, QUICKSTART_HREF } from "@/lib/otlp";
import EdgePage from "@/components/app/EdgePage.vue";
import Panel from "@/components/views/Panel.vue";
import PanelHeader from "@/components/views/PanelHeader.vue";
import ViewHeader from "@/components/views/ViewHeader.vue";
import {
  listEnvironmentsOptions,
  listProjectsOptions,
} from "@/generated/api/@tanstack/vue-query.gen";

useTitle("ctxflow");

const router = useRouter();
const queryClient = useQueryClient();
const { active, clear } = useActiveEnvironment();
const remembered = active.value;
const projectsQuery = useQuery(listProjectsOptions());
/** True until the landing knows whether it redirects: the list is not shown before. */
const resolving = ref(true);

/** The environments of a project, read through the shared cache; a failed read counts as none. */
async function environmentsOf(projectId: string) {
  try {
    return await queryClient.fetchQuery(
      listEnvironmentsOptions({ path: { projectId } }),
    );
  } catch {
    return [];
  }
}

/** Where `/` goes: the remembered environment when it still exists, else the only one there is. */
async function target(
  onlyProject: string | null,
): Promise<{ projectId: string; environmentId: string } | null> {
  const list = await environmentsOf(remembered?.projectId ?? onlyProject ?? "");
  if (remembered !== null) {
    if (list.some((e) => e.id === remembered.environmentId)) return remembered;
    // A deleted environment, or one of another organization, is forgotten instead of opened.
    clear();
    return null;
  }
  const [only] = list;
  return list.length === 1 && only !== undefined
    ? { projectId: only.projectId, environmentId: only.id }
    : null;
}

/** The environment with the newest data among the environments of every project the user sees. */
async function mostRecent(
  projectIds: string[],
): Promise<{ projectId: string; environmentId: string } | null> {
  const lists = await Promise.all(projectIds.map(environmentsOf));
  let newest: { projectId: string; environmentId: string; at: number } | null =
    null;
  for (const row of lists.flat()) {
    // The newest event of either side: an environment that only runs an ingestion has data too.
    const times = [
      row.status.lastEventAt,
      row.status.ingestion?.lastEventAt,
    ].flatMap((t) => (t == null ? [] : [Date.parse(t)]));
    const at = times.length === 0 ? null : Math.max(...times);
    if (at !== null && (newest === null || at > newest.at))
      newest = { projectId: row.projectId, environmentId: row.id, at };
  }
  return newest;
}

/** Reads the projects, then opens an environment's Health or shows the list. */
async function resolve(): Promise<void> {
  resolving.value = true;
  let projects;
  try {
    projects = await queryClient.fetchQuery(listProjectsOptions());
  } catch {
    // The query shows its error with a retry.
    resolving.value = false;
    return;
  }
  // Without a remembered environment, a user with a single project looks at its environments.
  const onlyProject = projects.length === 1 ? (projects[0]?.id ?? null) : null;
  const to =
    remembered === null && onlyProject === null
      ? await mostRecent(projects.map((p) => p.id))
      : ((await target(onlyProject)) ??
        (await mostRecent(projects.map((p) => p.id))));
  if (to !== null) {
    await router.replace(environmentPath(to.projectId, to.environmentId));
    return;
  }
  resolving.value = false;
}
void resolve();
</script>

<template>
  <QueryState
    page
    :pending="resolving"
    :error="projectsQuery.error.value"
    @retry="resolve()"
  >
    <EdgePage>
      <ViewHeader title="Home" />
      <div
        class="flex shrink-0 items-center gap-3 border-b border-border px-3.5 py-3"
      >
        <CtxflowLogo :size="32" />
        <div>
          <p class="text-lg font-semibold tracking-[-0.02em]">
            Context, <span class="text-gradient-brand">flowing.</span>
          </p>
          <p class="text-sm text-muted-foreground">
            What your agents read and what they did, from source to answer.
          </p>
        </div>
      </div>

      <div class="grid lg:grid-cols-2">
        <Panel :border="['b', 'r']" data-testid="home-projects">
          <template #header>
            <PanelHeader title="Your projects">
              <Button as-child variant="outline" size="xs"
                ><RouterLink to="/projects" data-testid="home-all-projects"
                  >All projects</RouterLink
                ></Button
              >
            </PanelHeader>
          </template>
          <p
            v-if="!projectsQuery.data.value?.length"
            class="px-3.5 py-3 text-sm text-muted-foreground"
          >
            No projects yet. Create one to get an API key and start sending
            traces.
          </p>
          <ul v-else class="flex flex-col divide-y divide-border">
            <li v-for="p in projectsQuery.data.value" :key="p.id">
              <RouterLink
                :to="`/projects/${p.id}`"
                class="flex items-center justify-between px-3.5 py-2 text-sm hover:bg-accent/40 hover:text-primary"
                :data-testid="`home-project-${p.slug}`"
              >
                <span>{{ p.name }}</span>
                <span class="font-mono text-[13px] text-muted-foreground">{{
                  p.slug
                }}</span>
              </RouterLink>
            </li>
          </ul>
        </Panel>

        <Panel :border="['b']">
          <template #header><PanelHeader title="Guides" /></template>
          <ul class="flex flex-col divide-y divide-border text-sm">
            <li class="px-3.5 py-2">
              <a
                :href="DOCS_HREF"
                target="_blank"
                rel="noopener noreferrer"
                class="text-primary underline-offset-4 hover:underline"
                data-testid="home-docs-onboarding"
                >Getting started</a
              >
            </li>
            <li class="px-3.5 py-2">
              <a
                :href="QUICKSTART_HREF"
                target="_blank"
                rel="noopener noreferrer"
                class="text-primary underline-offset-4 hover:underline"
                data-testid="home-docs-quickstart"
                >Send data from your agent (SDK and collector)</a
              >
            </li>
          </ul>
        </Panel>
      </div>
    </EdgePage>
  </QueryState>
</template>
