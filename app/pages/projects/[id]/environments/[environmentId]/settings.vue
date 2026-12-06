<script setup lang="ts">
/** Settings of an environment: ledger retention, rename and delete (owner and admin). */
import { toast } from "vue-sonner";
import DangerZone from "@/components/app/DangerZone.vue";
import RenameForm from "@/components/app/RenameForm.vue";
import LedgerRetention from "@/components/app/LedgerRetention.vue";
import type { DeleteResult } from "#shared/purge";
import type { EnvironmentSettings } from "#shared/tenancy";
import { errorMessage } from "@/lib/errors";

const env = await useEnvironmentView();
useHead({ title: () => `Settings · ${env.environmentName} · ctxflow` });

const { can } = useOrgRole();
const now = useClientNow();
const base = `/api/projects/${encodeURIComponent(env.projectId)}/environments/${encodeURIComponent(env.environmentId)}`;
const canManage = computed(() => can({ environment: ["delete"] }));
const { impact, open: deleteOpen } = useDeleteImpact(`${base}/delete-impact`);
const renaming = ref(false);

/* Ledger retention: days, or null to keep the evidence forever. */
const canEditRetention = computed(() => can({ environment: ["update"] }));
const {
  data: settings,
  error: settingsError,
  refresh: refreshSettings,
} = await useFetch<EnvironmentSettings>(`${base}/settings`);
const savingRetention = ref(false);

async function saveRetention(days: number | null): Promise<void> {
  savingRetention.value = true;
  try {
    await $fetch(`${base}/settings`, {
      method: "PATCH",
      body: { ledgerRetentionDays: days },
    });
    toast.success("Ledger retention saved.");
    await refreshSettings();
  } catch (e) {
    toast.error(errorMessage(e, "Could not save the ledger retention."));
  } finally {
    savingRetention.value = false;
  }
}

async function rename(name: string): Promise<void> {
  renaming.value = true;
  try {
    await $fetch(base, { method: "PATCH", body: { name } });
    toast.success("Environment renamed.");
    await env.reloadEnvironments();
    await refreshNuxtData();
  } catch (e) {
    toast.error(errorMessage(e, "Could not rename the environment."));
  } finally {
    renaming.value = false;
  }
}

const { deleting, remove } = useConfirmedDelete({
  request: () => $fetch<DeleteResult>(base, { method: "DELETE" }),
  label: "Environment",
  scope: "environment",
  cancelHint: "from the project page",
  open: deleteOpen,
  then: async () => {
    await navigateTo(`/projects/${encodeURIComponent(env.projectId)}`);
    await refreshNuxtData();
  },
});
</script>

<template>
  <div class="mx-auto flex max-w-3xl flex-col gap-4">
    <h1
      class="text-2xl font-semibold tracking-[-0.02em]"
      data-testid="view-title"
    >
      Settings
    </h1>
    <p
      v-if="settingsError"
      class="rounded-xl border border-destructive/40 bg-card p-4 text-sm text-destructive"
      data-testid="ledger-settings-error"
      role="alert"
    >
      {{ errorMessage(settingsError, "Could not load the ledger retention.") }}
    </p>
    <section
      v-else-if="settings"
      class="flex flex-col gap-4 rounded-xl border border-border bg-card p-4"
      aria-labelledby="ledger-settings"
      data-testid="ledger-settings"
    >
      <h2 id="ledger-settings" class="text-lg font-semibold tracking-[-0.01em]">
        Ledger
      </h2>
      <LedgerRetention
        :slug="env.environment.slug"
        :days="settings.ledgerRetentionDays"
        :can-edit="canEditRetention"
        :saving="savingRetention"
        @save="saveRetention"
      />
    </section>
    <RenameForm
      v-if="canManage"
      scope="environment"
      :name="env.environmentName"
      :renaming="renaming"
      @rename="rename"
    />
    <DangerZone
      v-if="now !== null"
      v-model:open="deleteOpen"
      scope="environment"
      :name="env.environmentName"
      :impact="impact ?? null"
      :now="now"
      :can-manage="canManage"
      :deleting="deleting"
      @delete="remove"
    />
  </div>
</template>
