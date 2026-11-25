<script setup lang="ts">
/** One project and its environments. */
import { toast } from "vue-sonner";
import { z } from "zod";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { errorMessage } from "@/lib/errors";
import { otlpEndpoint } from "@/lib/otlp";
import { ENVIRONMENT_NAV, environmentPath } from "@/lib/nav";

/** Views linked from each row. Keys is left out until its page exists (phase 3b). */
const VIEWS = ENVIRONMENT_NAV.filter((item) => item.id !== "keys");

const route = useRoute();
const id = String(route.params.id);
if (!z.uuid().safeParse(id).success) {
  throw createError({
    statusCode: 404,
    statusMessage: "Project not found",
    fatal: true,
  });
}
const eid = encodeURIComponent(id);
const endpoint = otlpEndpoint(useRequestURL().origin);
const { can } = useOrgRole();

const { data: project, error } = await useFetch(`/api/projects/${eid}`);
if (error.value) {
  throw createError({
    statusCode: error.value.statusCode,
    statusMessage: "Project not found",
    fatal: true,
  });
}
// The key the shell reads too: a new environment shows in the switcher at once.
const { data: environments, refresh } = await useProjectEnvironments(id);
useHead({ title: () => `${project.value?.name ?? "Project"} · ctxflow` });

const name = ref("");
const pending = ref(false);

async function create(): Promise<void> {
  if (name.value.trim() === "" || pending.value) return;
  pending.value = true;
  try {
    await $fetch(`/api/projects/${eid}/environments`, {
      method: "POST",
      body: { name: name.value },
    });
    name.value = "";
    await refresh();
  } catch (e) {
    toast.error(errorMessage(e, "Could not create the environment."));
  } finally {
    pending.value = false;
  }
}
</script>

<template>
  <section class="mx-auto flex max-w-3xl flex-col gap-6">
    <div>
      <NuxtLink
        to="/projects"
        class="text-sm text-muted-foreground hover:underline"
        >Projects</NuxtLink
      >
      <h1
        class="text-2xl font-semibold tracking-[-0.02em]"
        data-testid="project-title"
      >
        {{ project?.name }}
      </h1>
      <p class="font-mono text-[13px] text-muted-foreground">
        {{ project?.slug }}
      </p>
      <p class="text-[13px] text-muted-foreground">
        Project id
        <AppCopyId :value="id" label="project id" testid="project-id" />
      </p>
      <p class="text-[13px] text-muted-foreground">
        OTLP endpoint
        <AppCopyId
          :value="endpoint"
          label="OTLP endpoint"
          testid="project-endpoint"
        />
      </p>
    </div>

    <p
      v-if="can({ apiKey: ['create'] })"
      class="rounded-lg border border-border bg-card px-4 py-3 text-sm text-muted-foreground"
      data-testid="project-next-steps"
    >
      To see data: create an API key in an environment below, send traces to the
      endpoint above with that key, then open the environment views
      (Conversations, Tools, Documents, Usage). The first data shows up within
      about a minute.
    </p>

    <form
      v-if="can({ environment: ['create'] })"
      class="flex items-end gap-3"
      @submit.prevent="create"
    >
      <div class="flex flex-1 flex-col gap-1.75">
        <Label for="env-name">New environment</Label>
        <Input
          id="env-name"
          v-model="name"
          placeholder="qa"
          data-testid="env-name"
          :disabled="pending"
        />
      </div>
      <Button
        type="submit"
        data-testid="env-create"
        :disabled="pending || name.trim() === ''"
      >
        Add environment
      </Button>
    </form>

    <div class="rounded-xl border border-border bg-card">
      <Table data-testid="env-list">
        <TableHeader>
          <TableRow>
            <TableHead>Environment</TableHead>
            <TableHead>Views</TableHead>
            <TableHead>Id</TableHead>
            <TableHead class="text-right">Slug</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          <TableRow
            v-for="env in environments"
            :key="env.id"
            :data-testid="`env-row-${env.slug}`"
          >
            <TableCell>{{ env.name }}</TableCell>
            <TableCell>
              <span class="flex flex-wrap gap-x-3 gap-y-1 text-sm">
                <NuxtLink
                  v-for="item in VIEWS"
                  :key="item.id"
                  :to="environmentPath(id, env.id, item.segment)"
                  class="text-primary underline-offset-4 hover:underline"
                  :data-testid="`env-view-${env.slug}-${item.id}`"
                  >{{ item.label }}</NuxtLink
                >
              </span>
            </TableCell>
            <TableCell>
              <AppCopyId
                :value="env.id"
                label="environment id"
                :testid="`env-id-${env.slug}`"
              />
            </TableCell>
            <TableCell class="text-right">
              <Badge variant="soft" class="font-mono">{{ env.slug }}</Badge>
            </TableCell>
          </TableRow>
        </TableBody>
      </Table>
    </div>

    <template v-if="can({ apiKey: ['read'] })">
      <div
        v-for="env in environments"
        :key="env.id"
        class="flex flex-col gap-3 rounded-xl border border-border bg-card p-4"
      >
        <h2 class="text-lg font-semibold tracking-[-0.01em]">{{ env.name }}</h2>
        <AppApiKeys
          :project-id="id"
          :environment-id="env.id"
          :slug="env.slug"
        />
      </div>
    </template>
  </section>
</template>
