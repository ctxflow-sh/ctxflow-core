<script setup lang="ts">
/** One project and its environments. */
import { useMutation, useQuery, useQueryClient } from "@tanstack/vue-query";
import { useTitle } from "@vueuse/core";
import { computed, nextTick, ref, watch } from "vue";
import { RouterLink, useRoute, useRouter } from "vue-router";
import { toast } from "vue-sonner";
import CopyId from "@/components/app/CopyId.vue";
import DangerZone from "@/components/app/DangerZone.vue";
import EnvironmentList from "@/components/app/EnvironmentList.vue";
import ProjectExport from "@/components/app/ProjectExport.vue";
import ProjectKeys from "@/components/app/ProjectKeys.vue";
import ProjectStart from "@/components/app/ProjectStart.vue";
import PurgeNowDialog from "@/components/app/PurgeNowDialog.vue";
import QueryState from "@/components/app/QueryState.vue";
import RenameForm from "@/components/app/RenameForm.vue";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Switch } from "@/components/ui/switch";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { useCancelDeletion } from "@/composables/useCancelDeletion";
import { useClientNow } from "@/composables/useClientNow";
import { useConfirmedDelete } from "@/composables/useConfirmedDelete";
import { useDeleteImpact } from "@/composables/useDeleteImpact";
import { useOrgRole } from "@/composables/useOrgRole";
import { usePendingDeletions } from "@/composables/usePendingDeletions";
import { useProjectEnvironments } from "@/composables/useProjectEnvironments";
import { usePurgeNow } from "@/composables/usePurgeNow";
import { OWNER_OR_ADMIN_ONLY } from "@/lib/account-data";
import { errorMessage } from "@/lib/errors";
import { orpc } from "@/lib/orpc";
import { otlpEndpoint } from "@/lib/otlp";
import { integerRangeError, parseNumberInput } from "@/lib/validation";
import type { PendingDeletion as PendingItem } from "#shared/purge";
import {
  DEFAULT_TEXT_RETENTION_DAYS,
  MAX_TEXT_RETENTION_DAYS,
  type ProjectSettings,
} from "#shared/tenancy";
import ViewHeader from "@/components/views/ViewHeader.vue";

const route = useRoute();
const router = useRouter();
const queryClient = useQueryClient();
const id = String(route.params.id);
const eid = encodeURIComponent(id);
const endpoint = otlpEndpoint(location.origin);
const { can } = useOrgRole();

const projectQuery = useQuery(
  orpc.projects.get.queryOptions({ input: { projectId: id } }),
);
const project = projectQuery.data;
// The key the shell reads too: a new environment shows in the switcher at once.
const { data: environments, reload: reloadEnvironments } =
  useProjectEnvironments(id);
useTitle(() => `${project.value?.name ?? "Project"} · ctxflow`);

/** Text settings: «Store text» and how many days the text is kept. */
const settings = ref<ProjectSettings | null>(null);
const days = ref<number | null>(DEFAULT_TEXT_RETENTION_DAYS);
watch(
  project,
  (p) => {
    if (p === undefined) return;
    settings.value = {
      storeText: p.storeText,
      textRetentionDays: p.textRetentionDays,
    };
    days.value = p.textRetentionDays;
  },
  { immediate: true },
);
const saveProjectSettings = useMutation(
  orpc.projects.updateSettings.mutationOptions(),
);
const saving = computed(() => saveProjectSettings.isPending.value);
const canEditSettings = computed(() => can({ project: ["update"] }));
const daysError = computed(() =>
  integerRangeError(days.value, 1, MAX_TEXT_RETENTION_DAYS),
);
const daysValid = computed(() => daysError.value === null);

async function saveSettings(patch: Partial<ProjectSettings>): Promise<void> {
  if (saving.value) return;
  try {
    const saved = await saveProjectSettings.mutateAsync({
      projectId: id,
      ...patch,
    });
    settings.value = saved;
    days.value = saved.textRetentionDays;
    toast.success("Settings saved.");
  } catch (e) {
    toast.error(errorMessage(e, "Could not save the settings."));
  }
}

/* Rename and delete (the confirmation shows what goes). */
const canManage = computed(() => can({ project: ["delete"] }));
const now = useClientNow();
const { impact, open: deleteOpen } = useDeleteImpact(
  orpc.projects.deleteImpact.queryOptions({ input: { projectId: id } }),
);
const renameProject = useMutation(orpc.projects.update.mutationOptions());
const renaming = computed(() => renameProject.isPending.value);

async function rename(newName: string): Promise<void> {
  try {
    await renameProject.mutateAsync({ projectId: id, name: newName });
    toast.success("Project renamed.");
    await queryClient.invalidateQueries();
  } catch (e) {
    toast.error(errorMessage(e, "Could not rename the project."));
  }
}

/* Environments deleted in the last days: they stay listed until they are purged. */
const { list: deletedEnvironments, refresh: refreshDeleted } =
  usePendingDeletions(
    orpc.projects.deletedEnvironments.queryKey({ input: { projectId: id } }),
    () => orpc.projects.deletedEnvironments.call({ projectId: id }),
    canManage,
  );
const restoreEnvironment = useMutation(
  orpc.projectEnvironments.environments.restore.mutationOptions(),
);
const { restoring, cancel } = useCancelDeletion({
  noun: "environment",
  who: "owners and admins",
  refresh: () => Promise.all([reloadEnvironments(), refreshDeleted()]),
  focusId: (envId) => `env-live-${envId}`,
});
function cancelDeletion(env: PendingItem): Promise<boolean> {
  return cancel(env.id, () =>
    restoreEnvironment.mutateAsync({ projectId: id, environmentId: env.id }),
  );
}

/* "Delete now" of an environment: asks for the name, then the row shows "Purging…" until it is gone. */
const purgeEnvironment = useMutation(
  orpc.projectEnvironments.environments.purge.mutationOptions(),
);
const purgeNow = usePurgeNow({
  noun: "environment",
  who: "owners and admins",
  readImpact: (envId) =>
    orpc.projectEnvironments.environments.pendingImpact.call({
      projectId: id,
      environmentId: envId,
    }),
  items: () => deletedEnvironments.value,
  refresh: refreshDeleted,
  onGone: reloadEnvironments,
});
function confirmPurge(): Promise<void> {
  return purgeNow.confirm((envId) =>
    purgeEnvironment.mutateAsync({ projectId: id, environmentId: envId }),
  );
}

const deleteProject = useMutation(orpc.projects.delete.mutationOptions());
const { deleting, remove } = useConfirmedDelete({
  request: () => deleteProject.mutateAsync({ projectId: id }),
  label: "Project",
  scope: "project",
  cancelHint: "from the Projects list",
  open: deleteOpen,
  then: async () => {
    await router.push("/projects");
    await queryClient.invalidateQueries();
  },
});

/* Page tabs, kept in the URL (`?tab=`) so a link or a reload opens the same one. */
const PAGE_TABS = ["environments", "export", "settings"] as const;
type PageTab = (typeof PAGE_TABS)[number];
/** Underline style of the page tab triggers. */
const TAB_CLASS =
  "flex-none rounded-none border-0 border-b-2 border-transparent bg-transparent px-0.5 pb-2.5 text-muted-foreground data-[state=active]:border-primary data-[state=active]:bg-transparent data-[state=active]:text-foreground data-[state=active]:shadow-none dark:data-[state=active]:border-primary dark:data-[state=active]:bg-transparent";
const canExport = computed(() => can({ project: ["export"] }));
const pageTab = computed<PageTab>({
  get: () => {
    const q = route.query.tab;
    const tab = PAGE_TABS.find((t) => t === q) ?? "environments";
    return tab === "export" && !canExport.value ? "environments" : tab;
  },
  set: (tab) => {
    void router.replace({ query: { ...route.query, tab } });
  },
});

/* Keys: one section, the picked environment in the URL (`?env=<slug>`). */
const selectedEnv = computed<string>({
  get: () => {
    const q = route.query.env;
    const list = environments.value ?? [];
    return typeof q === "string" && list.some((e) => e.slug === q)
      ? q
      : (list[0]?.slug ?? "");
  },
  set: (slug) => {
    void router.replace({ query: { ...route.query, env: slug } });
  },
});
const showStart = computed(
  () =>
    can({ apiKey: ["create"] }) &&
    (environments.value ?? []).length > 0 &&
    !(environments.value ?? []).some((e) => e.status.lastEventAt !== null),
);
/** From the steps or a row's key count: open the keys of that environment and bring them into view. */
async function showKeys(slug?: string): Promise<void> {
  const target = slug ?? selectedEnv.value;
  await router.replace({
    query: { ...route.query, tab: "environments", env: target },
  });
  await nextTick();
  const el = document.getElementById("api-keys");
  el?.scrollIntoView({ behavior: "smooth", block: "start" });
  const tab = el?.querySelector<HTMLElement>(
    `[data-testid="keys-tab-${target}"]`,
  );
  const control =
    tab && tab.offsetParent !== null
      ? tab
      : el?.querySelector<HTMLElement>('[data-testid="keys-env-select"]');
  control?.focus({ preventScroll: true });
}

/* Export: plain downloads, streamed by the server. */
const exportBase = `/api/v1/projects/${eid}/export`;
// Same query as the shell's: one request serves both.
const usageQuery = useQuery(orpc.instance.usage.get.queryOptions());
const exhausted = computed(() => {
  const e = usageQuery.data.value?.exports;
  return e !== undefined && e.limit !== null && e.used >= e.limit;
});
/** The server counts the export when it starts: look again shortly after the click. */
function onExportClick(): void {
  setTimeout(() => void usageQuery.refetch(), 1500);
}
const csvHref = {
  events: `${exportBase}?format=csv&type=events`,
  text: `${exportBase}?format=csv&type=text`,
};

const createEnvironment = useMutation(
  orpc.projectEnvironments.environments.create.mutationOptions(),
);
/** True from the submit until the environments are read again: no second submit meanwhile. */
const pending = ref(false);

async function create(envName: string): Promise<void> {
  if (pending.value) return;
  pending.value = true;
  try {
    await createEnvironment.mutateAsync({ projectId: id, name: envName });
    await reloadEnvironments();
  } catch (e) {
    toast.error(errorMessage(e, "Could not create the environment."));
  } finally {
    pending.value = false;
  }
}
</script>

<template>
  <QueryState
    :pending="projectQuery.isPending.value"
    :error="projectQuery.error.value"
    @retry="projectQuery.refetch()"
  >
    <section class="mx-auto flex max-w-3xl flex-col gap-6">
      <div>
        <RouterLink
          to="/projects"
          class="text-sm text-muted-foreground hover:underline"
          >Projects</RouterLink
        >
        <ViewHeader
          v-if="project"
          :title="project.name"
          testid="project-title"
        />
        <p class="font-mono text-[13px] text-muted-foreground">
          {{ project?.slug }}
        </p>
        <p class="text-[13px] text-muted-foreground">
          Project id
          <CopyId :value="id" label="project id" testid="project-id" />
        </p>
        <p class="text-[13px] text-muted-foreground">
          OTLP endpoint
          <CopyId
            :value="endpoint"
            label="OTLP endpoint"
            testid="project-endpoint"
          />
        </p>
      </div>

      <ProjectStart
        v-if="showStart && environments"
        :project-id="id"
        :environments="environments"
        @create-key="showKeys()"
      />

      <Tabs v-model="pageTab" class="gap-6">
        <TabsList
          class="h-auto w-full justify-start gap-6 rounded-none border-b border-border bg-transparent p-0"
          aria-label="Project sections"
        >
          <TabsTrigger
            value="environments"
            :class="TAB_CLASS"
            data-testid="project-tab-environments"
            >Environments</TabsTrigger
          >
          <TabsTrigger
            v-if="canExport"
            value="export"
            :class="TAB_CLASS"
            data-testid="project-tab-export"
            >Export</TabsTrigger
          >
          <TabsTrigger
            value="settings"
            :class="TAB_CLASS"
            data-testid="project-tab-settings"
            >Project settings</TabsTrigger
          >
        </TabsList>

        <TabsContent value="environments" class="flex flex-col gap-8">
          <EnvironmentList
            v-if="environments"
            :project-id="id"
            :environments="environments"
            :deleted="deletedEnvironments ?? []"
            :now="now"
            :can-create="can({ environment: ['create'] })"
            :can-manage="canManage"
            :can-read-keys="can({ apiKey: ['read'] })"
            :creating="pending"
            :restoring="restoring.size > 0"
            :purging="purgeNow.purging.value"
            @create="create"
            @cancel="cancelDeletion"
            @purge="purgeNow.ask"
            @show-keys="showKeys"
          />

          <PurgeNowDialog
            v-model:open="purgeNow.open.value"
            noun="environment"
            :name="purgeNow.target.value?.name ?? ''"
            lost="its data and API keys"
            :loading="purgeNow.submitting.value"
            :impact="purgeNow.impact.value"
            :impact-state="purgeNow.impactState.value"
            :now="now"
            @confirm="confirmPurge"
          />

          <ProjectKeys
            v-if="can({ apiKey: ['read'] }) && environments?.length"
            v-model="selectedEnv"
            :project-id="id"
            :environments="environments"
            @changed="reloadEnvironments"
          />
        </TabsContent>

        <TabsContent
          v-if="canExport"
          value="export"
          class="flex flex-col gap-6"
        >
          <section
            class="flex flex-col gap-4 rounded-xl border border-border bg-card p-4"
            data-testid="project-export-section"
            @click="onExportClick"
          >
            <ProjectExport
              :ndjson-href="`${exportBase}?format=ndjson`"
              :csv-href="csvHref"
              :filename="project?.slug ?? 'project'"
              can-export
              :exhausted="exhausted"
            />
          </section>
        </TabsContent>

        <TabsContent value="settings" class="flex flex-col gap-6">
          <section
            v-if="settings"
            class="flex flex-col gap-4 rounded-xl border border-border bg-card p-4"
            aria-labelledby="text-settings"
            data-testid="text-settings"
          >
            <h2
              id="text-settings"
              class="text-lg font-semibold tracking-[-0.01em]"
            >
              Text
            </h2>
            <div class="flex items-start justify-between gap-4">
              <div class="flex flex-col gap-1">
                <Label for="store-text">Store text</Label>
                <p
                  class="text-sm text-muted-foreground"
                  data-testid="store-text-help"
                >
                  <template v-if="settings.storeText"
                    >Prompts, answers, chunks and tool results are kept for
                    {{ settings.textRetentionDays }} days, then deleted.
                    Metrics, hashes and lineage stay.</template
                  ><template v-else
                    >Off: ingestion rejects spans that carry text. Text already
                    stored is deleted after
                    {{ settings.textRetentionDays }} days.</template
                  >
                </p>
              </div>
              <Switch
                id="store-text"
                :model-value="settings.storeText"
                :disabled="!canEditSettings || saving"
                data-testid="store-text"
                @update:model-value="
                  (v: boolean) => saveSettings({ storeText: v })
                "
              />
            </div>
            <form
              class="flex items-end gap-3"
              @submit.prevent="
                daysValid &&
                days !== null &&
                saveSettings({ textRetentionDays: days })
              "
            >
              <div class="flex flex-col gap-1.75">
                <Label for="text-retention">Keep text (days)</Label>
                <Input
                  id="text-retention"
                  :model-value="days ?? ''"
                  type="number"
                  min="1"
                  :aria-invalid="!daysValid"
                  :aria-describedby="
                    daysValid ? undefined : 'text-retention-error'
                  "
                  :max="MAX_TEXT_RETENTION_DAYS"
                  class="w-28 tabular-nums"
                  data-testid="text-retention"
                  :disabled="!canEditSettings || saving"
                  @update:model-value="
                    (v: string | number) => (days = parseNumberInput(v))
                  "
                />
              </div>
              <Button
                v-if="canEditSettings"
                type="submit"
                variant="outline"
                aria-label="Save text retention"
                data-testid="text-retention-save"
                :disabled="
                  saving || !daysValid || days === settings.textRetentionDays
                "
              >
                Save
              </Button>
            </form>
            <p
              v-if="!canEditSettings"
              class="text-sm text-muted-foreground"
              data-testid="text-settings-readonly"
            >
              {{ OWNER_OR_ADMIN_ONLY }}
            </p>
            <p
              v-if="daysError !== null"
              id="text-retention-error"
              class="text-sm text-destructive"
              data-testid="text-retention-error"
            >
              {{ daysError }}
            </p>
          </section>
          <template v-if="canManage && now !== null">
            <RenameForm
              scope="project"
              :name="project?.name ?? ''"
              :renaming="renaming"
              @rename="rename"
            />
            <DangerZone
              v-model:open="deleteOpen"
              scope="project"
              :name="project?.name ?? ''"
              :impact="impact ?? null"
              :now="now"
              :deleting="deleting"
              @delete="remove"
            />
          </template>
        </TabsContent>
      </Tabs>
    </section>
  </QueryState>
</template>
