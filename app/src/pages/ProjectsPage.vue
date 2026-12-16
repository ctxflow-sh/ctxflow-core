<script setup lang="ts">
/** Projects of the active organization, with create for roles that may. */
import { useMutation, useQuery, useQueryClient } from "@tanstack/vue-query";
import { useTitle } from "@vueuse/core";
import { computed, ref, watch } from "vue";
import { RouterLink, useRouter } from "vue-router";
import { toast } from "vue-sonner";
import PendingDeletion from "@/components/app/PendingDeletion.vue";
import DemoTryButton from "@/components/demo/DemoTryButton.vue";
import PurgeNowDialog from "@/components/app/PurgeNowDialog.vue";
import QueryState from "@/components/app/QueryState.vue";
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
import { useCancelDeletion } from "@/composables/useCancelDeletion";
import { useClientNow } from "@/composables/useClientNow";
import {
  isDemoProject,
  useDemoAgentStatus,
  useDemoProject,
} from "@/composables/useDemoAgent";
import { useOrgRole } from "@/composables/useOrgRole";
import { usePendingDeletions } from "@/composables/usePendingDeletions";
import { usePurgeNow } from "@/composables/usePurgeNow";
import { errorMessage } from "@/lib/errors";
import { formatDate } from "@/lib/format";
import { orpc } from "@/lib/orpc";
import { requiredError } from "@/lib/validation";
import type { PendingDeletion as PendingItem } from "#shared/purge";
import ViewHeader from "@/components/views/ViewHeader.vue";

useTitle("Projects · ctxflow");

const router = useRouter();
const queryClient = useQueryClient();
const { can } = useOrgRole();
const now = useClientNow();
// The same query as the shell's: a refresh here reaches the switcher and the sidebar too.
const projectsQuery = useQuery(orpc.projects.list.queryOptions());
const projects = projectsQuery.data;
const demoStatus = useDemoAgentStatus();
const { project: demoProject } = useDemoProject();
/** The "Try the demo" button: the demo is on, the organization has none yet and the role may create projects. */
const showDemoButton = computed(
  () =>
    demoStatus.data.value?.enabled === true &&
    projectsQuery.isSuccess.value &&
    demoProject.value === undefined &&
    can({ project: ["create"] }),
);

/** Reads the projects again, here and in the shell. */
async function refresh(): Promise<void> {
  await queryClient.invalidateQueries({ queryKey: orpc.projects.list.key() });
}

/* Projects deleted in the last days: they stay listed until they are purged. */
const canRestore = computed(() => can({ project: ["delete"] }));
const { list: deletedProjects, refresh: refreshDeleted } = usePendingDeletions(
  () => orpc.org.deleted.projects.queryKey(),
  () => orpc.org.deleted.projects.call(),
  canRestore,
);
const restoreProject = useMutation(orpc.projects.restore.mutationOptions());
const { restoring, cancel } = useCancelDeletion({
  noun: "project",
  who: "owners and admins",
  focusId: (id) => `project-live-${id}`,
  refresh: () => Promise.all([refresh(), refreshDeleted()]),
});
function cancelDeletion(project: PendingItem): Promise<boolean> {
  return cancel(project.id, () =>
    restoreProject.mutateAsync({ projectId: project.id }),
  );
}

/* "Delete now": irreversible, confirmed by typing the name; the row shows "Purging…" until it is gone. */
const purgeProject = useMutation(orpc.projects.purge.mutationOptions());
const purgeNow = usePurgeNow({
  noun: "project",
  who: "owners and admins",
  readImpact: (id) => orpc.projects.pendingImpact.call({ projectId: id }),
  items: () => deletedProjects.value,
  refresh: refreshDeleted,
  onGone: refresh,
});
function purge(): Promise<void> {
  return purgeNow.confirm((id) => purgeProject.mutateAsync({ projectId: id }));
}

const name = ref("");
const createProject = useMutation(orpc.projects.create.mutationOptions());
/** True from the submit until the list is read again and the new project is open: no second submit meanwhile. */
const pending = ref(false);
/** Shown after a submit with an empty name; cleared when the user types again. */
const nameInvalid = ref(false);
watch(name, () => (nameInvalid.value = false));

async function create(): Promise<void> {
  if (pending.value) return;
  if (requiredError(name.value.trim(), "a project name") !== null) {
    nameInvalid.value = true;
    return;
  }
  pending.value = true;
  try {
    const created = await createProject.mutateAsync({ name: name.value });
    name.value = "";
    await refresh();
    await router.push(`/projects/${encodeURIComponent(created.id)}`);
  } catch (error) {
    toast.error(errorMessage(error, "Could not create the project."));
    await refresh();
  } finally {
    pending.value = false;
  }
}
</script>

<template>
  <section class="mx-auto flex max-w-3xl flex-col gap-6">
    <div class="flex items-start justify-between gap-4">
      <div>
        <ViewHeader title="Projects" />
        <p class="text-sm text-muted-foreground">
          A project is the isolation boundary: its data and keys never mix with
          another project.
        </p>
      </div>
      <DemoTryButton v-if="showDemoButton" />
    </div>

    <form
      v-if="can({ project: ['create'] })"
      class="flex flex-col gap-1.5"
      novalidate
      @submit.prevent="create"
    >
      <div class="flex items-end gap-3">
        <div class="flex flex-1 flex-col gap-1.75">
          <Label for="project-name">New project</Label>
          <Input
            id="project-name"
            v-model="name"
            placeholder="support-agent"
            data-testid="project-name"
            :aria-invalid="nameInvalid"
            :aria-describedby="nameInvalid ? 'project-name-error' : undefined"
            :disabled="pending"
          />
        </div>
        <Button type="submit" data-testid="project-create" :disabled="pending">
          Create project
        </Button>
      </div>
      <p
        v-if="nameInvalid"
        id="project-name-error"
        role="alert"
        class="text-sm text-destructive"
        data-testid="project-name-error"
      >
        Enter a project name.
      </p>
    </form>

    <QueryState
      :pending="projectsQuery.isPending.value"
      :error="projectsQuery.error.value"
      @retry="projectsQuery.refetch()"
    >
      <div class="rounded-xl border border-border bg-card">
        <Table data-testid="project-list">
          <TableHeader>
            <TableRow>
              <TableHead>Name</TableHead>
              <TableHead>Slug</TableHead>
              <TableHead class="text-right">Created</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            <TableRow
              v-if="!projects?.length && !deletedProjects.length"
              data-testid="project-empty"
            >
              <TableCell colspan="3" class="text-center text-muted-foreground">
                No projects yet.
              </TableCell>
            </TableRow>
            <TableRow
              v-for="p in projects"
              :id="`project-live-${p.id}`"
              :key="p.id"
              tabindex="-1"
              class="relative outline-none"
              :data-testid="`project-row-${p.slug}`"
            >
              <TableCell>
                <RouterLink
                  :to="`/projects/${p.id}`"
                  class="outline-none after:absolute after:inset-0 hover:text-primary focus-visible:underline"
                  >{{ p.name }}</RouterLink
                >
                <Badge
                  v-if="isDemoProject(p)"
                  variant="soft"
                  class="ml-2 px-2 py-0 text-[11px]"
                  :data-testid="`project-demo-badge-${p.slug}`"
                  >Demo</Badge
                >
              </TableCell>
              <TableCell class="font-mono text-[13px]">{{ p.slug }}</TableCell>
              <TableCell class="text-right text-muted-foreground">{{
                formatDate(p.createdAt)
              }}</TableCell>
            </TableRow>
            <TableRow
              v-for="p in deletedProjects"
              :key="p.id"
              class="bg-destructive/5 text-muted-foreground"
              :data-testid="`project-pending-${p.id}`"
            >
              <TableCell colspan="3">
                <PendingDeletion
                  :name="p.name"
                  :purge-after="p.purgeAfter"
                  :testid="`project-cancel-deletion-${p.id}`"
                  lost="its environments, data and API keys"
                  :can-cancel="canRestore"
                  :can-purge="canRestore"
                  :purging="purgeNow.purging.value.has(p.id)"
                  :busy="restoring.size > 0"
                  @cancel="cancelDeletion(p)"
                  @purge="purgeNow.ask(p)"
                />
              </TableCell>
            </TableRow>
          </TableBody>
        </Table>
      </div>
    </QueryState>
    <PurgeNowDialog
      v-model:open="purgeNow.open.value"
      noun="project"
      :name="purgeNow.target.value?.name ?? ''"
      lost="its environments, data and API keys"
      :loading="purgeNow.submitting.value"
      :impact="purgeNow.impact.value"
      :impact-state="purgeNow.impactState.value"
      :now="now"
      @confirm="purge"
    />
  </section>
</template>
