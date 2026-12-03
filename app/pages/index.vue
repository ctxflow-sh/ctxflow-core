<script setup lang="ts">
/**
 * Landing of a signed-in user. It goes to an environment's Health: the last one viewed (the cookie
 * of `useActiveEnvironment`) when it still exists, else the only one the user can see, else the
 * one that received data most recently (newest `lastEventAt` of either side of its status) among all of them. With none
 * of these (no environment has data yet) it lists the projects and the guides.
 */
import CtxflowLogo from "@/components/brand/CtxflowLogo.vue";
import { Button } from "@/components/ui/button";
import type { EnvironmentRow } from "#shared/environment-status";
import { environmentPath } from "@/lib/nav";
import { DOCS_HREF, QUICKSTART_HREF } from "@/lib/otlp";

useHead({ title: "ctxflow" });

const { active, clear } = useActiveEnvironment();
const remembered = active.value;
const { data: projects } = await useFetch("/api/projects");
// Without a remembered environment, a user with a single project looks at its environments.
const onlyProject =
  projects.value?.length === 1 ? (projects.value[0]?.id ?? null) : null;
const { data: environments } = await useProjectEnvironments(
  remembered?.projectId ?? onlyProject,
);

/** Where `/` goes: the remembered environment when it still exists, else the only one there is. */
function target(): { projectId: string; environmentId: string } | null {
  const list = environments.value ?? [];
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
async function mostRecent(): Promise<{
  projectId: string;
  environmentId: string;
} | null> {
  const fetcher = useRequestFetch();
  // A project whose request fails (403, 500) is skipped: `/` falls back to the project list.
  const settled = await Promise.allSettled(
    (projects.value ?? []).map((p) =>
      fetcher<EnvironmentRow[]>(
        `/api/projects/${encodeURIComponent(p.id)}/environments`,
      ),
    ),
  );
  const lists = settled.flatMap((r) =>
    r.status === "fulfilled" ? [r.value] : [],
  );
  let newest: { row: EnvironmentRow; at: number } | null = null;
  for (const row of lists.flat()) {
    // The newest event of either side: an environment that only runs an ingestion has data too.
    const times = [
      row.status.lastEventAt,
      row.status.ingestion?.lastEventAt,
    ].flatMap((t) => (t == null ? [] : [Date.parse(t)]));
    const at = times.length === 0 ? null : Math.max(...times);
    if (at !== null && (newest === null || at > newest.at))
      newest = { row, at };
  }
  return newest === null
    ? null
    : { projectId: newest.row.projectId, environmentId: newest.row.id };
}

const to = target() ?? (await mostRecent());
if (to !== null) {
  await navigateTo(environmentPath(to.projectId, to.environmentId), {
    replace: true,
  });
}
</script>

<template>
  <section class="mx-auto flex max-w-3xl flex-col gap-8 py-8">
    <div class="flex items-center gap-4">
      <CtxflowLogo :size="48" />
      <div>
        <h1 class="text-3xl font-semibold tracking-[-0.03em]">
          Context, <span class="text-gradient-brand">flowing.</span>
        </h1>
        <p class="text-muted-foreground">
          What your agents read and what they did, from source to answer.
        </p>
      </div>
    </div>

    <div class="flex flex-col gap-3" data-testid="home-projects">
      <h2 class="text-sm font-medium">Your projects</h2>
      <p v-if="!projects?.length" class="text-sm text-muted-foreground">
        No projects yet. Create one to get an API key and start sending traces.
      </p>
      <ul
        v-else
        class="flex flex-col divide-y divide-border rounded-xl border border-border bg-card"
      >
        <li v-for="p in projects" :key="p.id">
          <NuxtLink
            :to="`/projects/${p.id}`"
            class="flex items-center justify-between px-4 py-3 hover:text-primary"
            :data-testid="`home-project-${p.slug}`"
          >
            <span>{{ p.name }}</span>
            <span class="font-mono text-[13px] text-muted-foreground">{{
              p.slug
            }}</span>
          </NuxtLink>
        </li>
      </ul>
      <div>
        <Button as-child variant="outline" size="sm"
          ><NuxtLink to="/projects" data-testid="home-all-projects"
            >All projects</NuxtLink
          ></Button
        >
      </div>
    </div>

    <div class="flex flex-col gap-2">
      <h2 class="text-sm font-medium">Guides</h2>
      <ul class="flex flex-col gap-1 text-sm">
        <li>
          <NuxtLink
            :to="DOCS_HREF"
            target="_blank"
            class="text-primary underline-offset-4 hover:underline"
            data-testid="home-docs-onboarding"
            >Getting started</NuxtLink
          >
        </li>
        <li>
          <NuxtLink
            :to="QUICKSTART_HREF"
            target="_blank"
            class="text-primary underline-offset-4 hover:underline"
            data-testid="home-docs-quickstart"
            >Send data from your agent (SDK and collector)</NuxtLink
          >
        </li>
      </ul>
    </div>
  </section>
</template>
