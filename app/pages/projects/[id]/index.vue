<script setup lang="ts">
/** One project and its environments. */
import { toast } from "vue-sonner";
import { z } from "zod";
import DangerZone from "@/components/app/DangerZone.vue";
import RenameForm from "@/components/app/RenameForm.vue";
import EnvironmentList from "@/components/app/EnvironmentList.vue";
import ProjectKeys from "@/components/app/ProjectKeys.vue";
import ProjectStart from "@/components/app/ProjectStart.vue";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import PurgeNowDialog from "@/components/app/PurgeNowDialog.vue";
import ProjectExport from "@/components/app/ProjectExport.vue";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Switch } from "@/components/ui/switch";
import {
  DEFAULT_TEXT_RETENTION_DAYS,
  MAX_TEXT_RETENTION_DAYS,
  type ProjectSettings,
} from "#shared/tenancy";
import type {
  DeleteResult,
  PendingDeletion as PendingItem,
  PurgeNowResult,
  RestoreResult,
} from "#shared/purge";
import type { Usage } from "#shared/limits";
import { OWNER_OR_ADMIN_ONLY } from "@/lib/account-data";
import { integerRangeError, parseNumberInput } from "@/lib/validation";
import { errorMessage } from "@/lib/errors";
import { otlpEndpoint } from "@/lib/otlp";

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

const {
  data: project,
  error,
  refresh: refreshProject,
} = await useFetch(`/api/projects/${eid}`);
if (error.value) {
  throw createError({
    statusCode: error.value.statusCode,
    statusMessage: "Project not found",
    fatal: true,
  });
}
// The key the shell reads too: a new environment shows in the switcher at once.
const { data: environments, reload: reloadEnvironments } =
  await useProjectEnvironments(id);
useHead({ title: () => `${project.value?.name ?? "Project"} · ctxflow` });

const pending = ref(false);

/** Text settings (ADR-014): «Store text» and how many days the text is kept. */
const settings = ref<ProjectSettings | null>(
  project.value
    ? {
        storeText: project.value.storeText,
        textRetentionDays: project.value.textRetentionDays,
      }
    : null,
);
const days = ref<number | null>(
  settings.value?.textRetentionDays ?? DEFAULT_TEXT_RETENTION_DAYS,
);
const saving = ref(false);
const canEditSettings = computed(() => can({ project: ["update"] }));
const daysError = computed(() =>
  integerRangeError(days.value, 1, MAX_TEXT_RETENTION_DAYS),
);
const daysValid = computed(() => daysError.value === null);

async function saveSettings(patch: Partial<ProjectSettings>): Promise<void> {
  if (saving.value) return;
  saving.value = true;
  try {
    settings.value = await $fetch<ProjectSettings>(
      `/api/projects/${eid}/settings`,
      { method: "PATCH", body: patch },
    );
    days.value = settings.value.textRetentionDays;
    toast.success("Settings saved.");
  } catch (e) {
    toast.error(errorMessage(e, "Could not save the settings."));
  } finally {
    saving.value = false;
  }
}

/* Rename and delete (the confirmation shows what goes). */
const canManage = computed(() => can({ project: ["delete"] }));
const now = useClientNow();
const { impact, open: deleteOpen } = useDeleteImpact(
  `/api/projects/${eid}/delete-impact`,
);
const renaming = ref(false);

async function rename(newName: string): Promise<void> {
  renaming.value = true;
  try {
    await $fetch(`/api/projects/${eid}`, {
      method: "PATCH",
      body: { name: newName },
    });
    toast.success("Project renamed.");
    await Promise.all([refreshProject(), refreshNuxtData()]);
  } catch (e) {
    toast.error(errorMessage(e, "Could not rename the project."));
  } finally {
    renaming.value = false;
  }
}

/* Environments deleted in the last days: they stay listed until they are purged. */
const { list: deletedEnvironments, refresh: refreshDeleted } =
  usePendingDeletions(`/api/projects/${eid}/deleted-environments`, canManage);
const { restoring, cancel } = useCancelDeletion({
  noun: "environment",
  who: "owners and admins",
  refresh: () => Promise.all([reloadEnvironments(), refreshDeleted()]),
  focusId: (id) => `env-live-${id}`,
});
function cancelDeletion(env: PendingItem): Promise<boolean> {
  return cancel(env.id, () =>
    $fetch<RestoreResult>(
      `/api/projects/${eid}/environments/${encodeURIComponent(env.id)}/restore`,
      { method: "POST" },
    ),
  );
}

/* "Delete now" of an environment: asks for the name, then the row shows "Purging…" until it is gone. */
const purgeNow = usePurgeNow({
  noun: "environment",
  who: "owners and admins",
  impactUrl: (envId) =>
    `/api/projects/${eid}/environments/${encodeURIComponent(envId)}/pending-impact`,
  items: () => deletedEnvironments.value,
  refresh: refreshDeleted,
  onGone: reloadEnvironments,
});
function confirmPurge(): Promise<void> {
  return purgeNow.confirm((envId) =>
    $fetch<PurgeNowResult>(
      `/api/projects/${eid}/environments/${encodeURIComponent(envId)}/purge`,
      { method: "POST" },
    ),
  );
}

const { deleting, remove } = useConfirmedDelete({
  request: () =>
    $fetch<DeleteResult>(`/api/projects/${eid}`, { method: "DELETE" }),
  label: "Project",
  scope: "project",
  cancelHint: "from the Projects list",
  open: deleteOpen,
  then: async () => {
    await navigateTo("/projects");
    await refreshNuxtData();
  },
});

const router = useRouter();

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
const exportBase = `/api/projects/${eid}/export`;
// Same key as the app layout: one request serves both.
const { data: usage, refresh: refreshUsage } = useFetch<Usage>("/api/usage", {
  key: "org-usage",
  server: false,
  lazy: true,
});
const exhausted = computed(() => {
  const e = usage.value?.exports;
  return e !== undefined && e.limit !== null && e.used >= e.limit;
});
/** The server counts the export when it starts: look again shortly after the click. */
function onExportClick(): void {
  setTimeout(() => void refreshUsage(), 1500);
}
const csvHref = {
  events: `${exportBase}?format=csv&type=events`,
  text: `${exportBase}?format=csv&type=text`,
};

async function create(envName: string): Promise<void> {
  if (pending.value) return;
  pending.value = true;
  try {
    await $fetch(`/api/projects/${eid}/environments`, {
      method: "POST",
      body: { name: envName },
    });
    await reloadEnvironments();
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

      <TabsContent v-if="canExport" value="export" class="flex flex-col gap-6">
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
                  {{ settings.textRetentionDays }} days, then deleted. Metrics,
                  hashes and lineage stay.</template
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
</template>
