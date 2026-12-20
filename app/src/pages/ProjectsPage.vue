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
import { requiredError } from "@/lib/validation";
import EdgePage from "@/components/app/EdgePage.vue";
import PageNote from "@/components/app/PageNote.vue";
import Panel from "@/components/views/Panel.vue";
import ViewHeader from "@/components/views/ViewHeader.vue";
import {
  CARD_BODY,
  CARD_CELL,
  CARD_HEAD,
  CARD_ROW,
  CARD_TABLE,
} from "@/lib/table-cards";
import {
  createProjectMutation,
  listDeletedProjectsQueryKey,
  listProjectsOptions,
  listProjectsQueryKey,
  purgeProjectNowMutation,
  restoreProjectMutation,
} from "@/generated/api/@tanstack/vue-query.gen";
import {
  getProjectPendingImpact,
  listDeletedProjects,
} from "@/generated/api/sdk.gen";
import type { PurgePendingDeletionBody as PendingItem } from "@/generated/api/types.gen";

useTitle("Projects · ctxflow");

const router = useRouter();
const queryClient = useQueryClient();
const { can } = useOrgRole();
const now = useClientNow();
// The same query as the shell's: a refresh here reaches the switcher and the sidebar too.
const projectsQuery = useQuery(listProjectsOptions());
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
  await queryClient.invalidateQueries({ queryKey: listProjectsQueryKey() });
}

/* Projects deleted in the last days: they stay listed until they are purged. */
const canRestore = computed(() => can({ project: ["delete"] }));
const { list: deletedProjects, refresh: refreshDeleted } = usePendingDeletions(
  () => listDeletedProjectsQueryKey(),
  () => listDeletedProjects({ throwOnError: true }).then((r) => r.data),
  canRestore,
);
const restoreProject = useMutation(restoreProjectMutation());
const { restoring, cancel } = useCancelDeletion({
  noun: "project",
  who: "owners and admins",
  focusId: (id) => `project-live-${id}`,
  refresh: () => Promise.all([refresh(), refreshDeleted()]),
});
function cancelDeletion(project: PendingItem): Promise<boolean> {
  return cancel(project.id, () =>
    restoreProject.mutateAsync({ path: { projectId: project.id } }),
  );
}

/* "Delete now": irreversible, confirmed by typing the name; the row shows "Purging…" until it is gone. */
const purgeProject = useMutation(purgeProjectNowMutation());
const purgeNow = usePurgeNow({
  noun: "project",
  who: "owners and admins",
  readImpact: (id) =>
    getProjectPendingImpact({
      path: { projectId: id },
      throwOnError: true,
    }).then((r) => r.data),
  items: () => deletedProjects.value,
  refresh: refreshDeleted,
  onGone: refresh,
});
function purge(): Promise<void> {
  return purgeNow.confirm((id) =>
    purgeProject.mutateAsync({ path: { projectId: id } }),
  );
}

const name = ref("");
const createProject = useMutation(createProjectMutation());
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
    const created = await createProject.mutateAsync({
      body: { name: name.value },
    });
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
  <EdgePage data-testid="projects-page">
    <ViewHeader title="Projects" />
    <PageNote>
      A project is the isolation boundary: its data and keys never mix with
      another project.
    </PageNote>

    <div
      v-if="can({ project: ['create'] }) || showDemoButton"
      class="flex shrink-0 flex-wrap items-center gap-x-3 gap-y-1.5 border-b border-border px-3.5 py-2"
    >
      <form
        v-if="can({ project: ['create'] })"
        class="flex min-w-0 flex-1 flex-wrap items-center gap-x-3 gap-y-1.5"
        novalidate
        @submit.prevent="create"
      >
        <Label for="project-name" class="text-sm">New project</Label>
        <Input
          id="project-name"
          v-model="name"
          size="sm"
          placeholder="support-agent"
          class="w-full sm:w-64"
          data-testid="project-name"
          :aria-invalid="nameInvalid"
          :aria-describedby="nameInvalid ? 'project-name-error' : undefined"
          :disabled="pending"
        />
        <Button
          type="submit"
          size="sm"
          data-testid="project-create"
          :disabled="pending || name.trim() === ''"
        >
          Create project
        </Button>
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
      <DemoTryButton v-if="showDemoButton" class="ml-auto" />
    </div>

    <QueryState
      :pending="projectsQuery.isPending.value"
      :error="projectsQuery.error.value"
      @retry="projectsQuery.refetch()"
    >
      <Panel scroll>
        <Table size="dense" :class="CARD_TABLE" data-testid="project-list">
          <TableHeader :class="CARD_HEAD">
            <TableRow>
              <TableHead>Name</TableHead>
              <TableHead>Slug</TableHead>
              <TableHead class="text-right">Created</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody :class="CARD_BODY">
            <TableRow
              v-if="!projects?.length && !deletedProjects.length"
              :class="CARD_ROW"
              data-testid="project-empty"
            >
              <TableCell
                colspan="3"
                :class="CARD_CELL"
                class="text-center text-muted-foreground max-md:col-span-2"
              >
                No projects yet.
              </TableCell>
            </TableRow>
            <TableRow
              v-for="p in projects"
              :id="`project-live-${p.id}`"
              :key="p.id"
              tabindex="-1"
              :class="CARD_ROW"
              class="relative outline-none"
              :data-testid="`project-row-${p.slug}`"
            >
              <TableCell :class="CARD_CELL" class="max-md:col-span-2">
                <RouterLink
                  :to="`/projects/${p.id}`"
                  class="font-medium outline-none after:absolute after:inset-0 hover:text-primary focus-visible:underline"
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
              <TableCell :class="CARD_CELL" class="font-mono text-[13px]">{{
                p.slug
              }}</TableCell>
              <TableCell
                :class="CARD_CELL"
                class="text-right text-muted-foreground"
                >{{ formatDate(p.createdAt) }}</TableCell
              >
            </TableRow>
            <TableRow
              v-for="p in deletedProjects"
              :key="p.id"
              :class="CARD_ROW"
              class="bg-destructive/5 text-muted-foreground"
              :data-testid="`project-pending-${p.id}`"
            >
              <TableCell
                colspan="3"
                :class="CARD_CELL"
                class="max-md:col-span-2"
              >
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
      </Panel>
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
  </EdgePage>
</template>
