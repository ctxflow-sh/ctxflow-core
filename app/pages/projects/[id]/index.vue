<script setup lang="ts">
/** One project and its environments. */
import { toast } from "vue-sonner";
import { z } from "zod";
import DangerZone from "@/components/app/DangerZone.vue";
import PendingDeletion from "@/components/app/PendingDeletion.vue";
import PurgeNowDialog from "@/components/app/PurgeNowDialog.vue";
import ProjectExport from "@/components/app/ProjectExport.vue";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Switch } from "@/components/ui/switch";
import {
  DEFAULT_TEXT_RETENTION_DAYS,
  MAX_TEXT_RETENTION_DAYS,
  type ProjectSettings,
} from "#shared/tenancy";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import type {
  DeleteResult,
  PendingDeletion as PendingItem,
  PurgeNowResult,
  RestoreResult,
} from "#shared/purge";
import type { Usage } from "#shared/limits";
import { errorMessage } from "@/lib/errors";
import { otlpEndpoint } from "@/lib/otlp";
import { ENVIRONMENT_NAV, environmentPath } from "@/lib/nav";

/** Views linked from each row. */
const VIEWS = ENVIRONMENT_NAV;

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

const name = ref("");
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
const days = ref<number>(
  settings.value?.textRetentionDays ?? DEFAULT_TEXT_RETENTION_DAYS,
);
const saving = ref(false);
const canEditSettings = computed(() => can({ project: ["update"] }));
const daysValid = computed(
  () =>
    Number.isInteger(days.value) &&
    days.value >= 1 &&
    days.value <= MAX_TEXT_RETENTION_DAYS,
);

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
  canManage,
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
  items: () => deletedEnvironments.value,
  refresh: refreshDeleted,
  onGone: reloadEnvironments,
});
function purgeEnvironment(env: PendingItem): void {
  purgeNow.ask(env);
}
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
  cancelHint: "from the Projects list",
  open: deleteOpen,
  then: async () => {
    await navigateTo("/projects");
    await refreshNuxtData();
  },
});

/* Export: plain downloads, streamed by the server. */
const canExport = computed(() => can({ project: ["export"] }));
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

async function create(): Promise<void> {
  if (name.value.trim() === "" || pending.value) return;
  pending.value = true;
  try {
    await $fetch(`/api/projects/${eid}/environments`, {
      method: "POST",
      body: { name: name.value },
    });
    name.value = "";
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

    <section
      v-if="settings"
      class="flex flex-col gap-4 rounded-xl border border-border bg-card p-4"
      aria-labelledby="text-settings"
      data-testid="text-settings"
    >
      <h2 id="text-settings" class="text-lg font-semibold tracking-[-0.01em]">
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
              >Off: ingestion rejects spans that carry text. Text already stored
              is deleted after {{ settings.textRetentionDays }} days.</template
            >
          </p>
        </div>
        <Switch
          id="store-text"
          :model-value="settings.storeText"
          :disabled="!canEditSettings || saving"
          data-testid="store-text"
          @update:model-value="(v: boolean) => saveSettings({ storeText: v })"
        />
      </div>
      <form
        class="flex items-end gap-3"
        @submit.prevent="saveSettings({ textRetentionDays: days })"
      >
        <div class="flex flex-col gap-1.75">
          <Label for="text-retention">Keep text (days)</Label>
          <Input
            id="text-retention"
            :model-value="days"
            type="number"
            min="1"
            :max="MAX_TEXT_RETENTION_DAYS"
            class="w-28 tabular-nums"
            data-testid="text-retention"
            :disabled="!canEditSettings || saving"
            @update:model-value="(v: string | number) => (days = Number(v))"
          />
        </div>
        <Button
          v-if="canEditSettings"
          type="submit"
          variant="outline"
          data-testid="text-retention-save"
          :disabled="
            saving || !daysValid || days === settings.textRetentionDays
          "
        >
          Save
        </Button>
      </form>
    </section>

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
            :id="`env-live-${env.id}`"
            :key="env.id"
            tabindex="-1"
            class="outline-none focus-visible:bg-muted/50"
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
          <TableRow
            v-for="env in deletedEnvironments"
            :key="env.id"
            class="bg-destructive/5 text-muted-foreground"
            :data-testid="`env-pending-${env.id}`"
          >
            <TableCell colspan="4">
              <!-- Sticky and as wide as the screen: the button stays in reach where the table scrolls. -->
              <div
                class="sticky left-0 flex w-[min(100%,calc(100vw-4rem))] flex-wrap items-center justify-between gap-x-4 gap-y-2"
              >
                <PendingDeletion
                  :name="env.name"
                  :purge-after="env.purgeAfter"
                  :testid="`env-cancel-deletion-${env.id}`"
                  lost="its data and API keys"
                  :can-cancel="canManage"
                  :can-purge="canManage"
                  :purging="env.purging || purgeNow.purging.value.has(env.id)"
                  :busy="restoring.size > 0"
                  @cancel="cancelDeletion(env)"
                  @purge="purgeEnvironment(env)"
                />
              </div>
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

    <section
      v-if="canExport"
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

    <PurgeNowDialog
      v-model:open="purgeNow.open.value"
      noun="environment"
      :name="purgeNow.target.value?.name ?? ''"
      lost="its data and API keys"
      :loading="purgeNow.submitting.value"
      @confirm="confirmPurge"
    />

    <DangerZone
      v-if="canManage && now !== null"
      v-model:open="deleteOpen"
      scope="project"
      :name="project?.name ?? ''"
      :impact="impact ?? null"
      :now="now"
      :renaming="renaming"
      :deleting="deleting"
      @rename="rename"
      @delete="remove"
    />
  </section>
</template>
