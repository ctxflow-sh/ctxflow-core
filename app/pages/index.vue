<script setup lang="ts">
/** Landing of a signed-in user: the projects of the active organization and the guides. */
import CtxflowLogo from "@/components/brand/CtxflowLogo.vue";
import { Button } from "@/components/ui/button";
import { environmentPath } from "@/lib/nav";
import { DOCS_HREF, QUICKSTART_HREF } from "@/lib/otlp";

useHead({ title: "ctxflow" });

const { data: projects } = await useFetch("/api/projects");
const { active } = useActiveEnvironment();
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
          What your agents read, what they used and what they did, from source
          to answer.
        </p>
      </div>
    </div>

    <div v-if="active !== null">
      <Button as-child size="lg"
        ><NuxtLink
          :to="
            environmentPath(
              active.projectId,
              active.environmentId,
              'conversations',
            )
          "
          data-testid="home-last-environment"
          >Continue where you left off</NuxtLink
        ></Button
      >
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
            class="text-primary underline-offset-4 hover:underline"
            data-testid="home-docs-onboarding"
            >Getting started</NuxtLink
          >
        </li>
        <li>
          <NuxtLink
            :to="QUICKSTART_HREF"
            class="text-primary underline-offset-4 hover:underline"
            data-testid="home-docs-quickstart"
            >Send data from your agent (SDK and collector)</NuxtLink
          >
        </li>
      </ul>
    </div>
  </section>
</template>
