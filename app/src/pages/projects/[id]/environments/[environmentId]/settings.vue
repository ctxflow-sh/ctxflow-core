<script setup lang="ts">
/** Settings of an environment: ledger retention, rename, API keys and delete (owner and admin). */
import { useMutation, useQuery, useQueryClient } from "@tanstack/vue-query";
import { useTitle } from "@vueuse/core";
import { computed, nextTick, ref, watch } from "vue";
import { useRoute, useRouter } from "vue-router";
import { toast } from "vue-sonner";
import { useClientNow } from "@/composables/useClientNow";
import { useConfirmedDelete } from "@/composables/useConfirmedDelete";
import { useDeleteImpact } from "@/composables/useDeleteImpact";
import EnvironmentBoundary from "@/components/views/EnvironmentBoundary.vue";
import { useEnvironmentView } from "@/composables/useEnvironmentView";
import { useOrgRole } from "@/composables/useOrgRole";
import DangerZone from "@/components/app/DangerZone.vue";
import RenameForm from "@/components/app/RenameForm.vue";
import LedgerRetention from "@/components/app/LedgerRetention.vue";
import EnvironmentKeys from "@/components/views/EnvironmentKeys.vue";
import { errorMessage } from "@/lib/errors";
import EdgePage from "@/components/app/EdgePage.vue";
import SettingsSection from "@/components/views/SettingsSection.vue";
import ViewHeader from "@/components/views/ViewHeader.vue";
import {
  deleteEnvironmentMutation,
  getEnvironmentDeleteImpactOptions,
  getEnvironmentSettingsOptions,
  listLedgerEventsOptions,
  renameEnvironmentMutation,
  updateEnvironmentSettingsMutation,
} from "@/generated/api/@tanstack/vue-query.gen";

/** Scrolls to a section and moves focus to it, so a keyboard user lands there. */
function goTo(id: string): void {
  const el = document.getElementById(id);
  if (el === null) return;
  el.scrollIntoView({ block: "start" });
  el.focus({ preventScroll: true });
}

const env = useEnvironmentView();
const route = useRoute();
useTitle(() => `Settings · ${env.environmentName.value} · ctxflow`);

const { can } = useOrgRole();
const now = useClientNow();
const queryClient = useQueryClient();
const router = useRouter();
const params = { projectId: env.projectId, environmentId: env.environmentId };
const canManage = computed(() => can({ environment: ["delete"] }));
const { impact, open: deleteOpen } = useDeleteImpact(
  getEnvironmentDeleteImpactOptions({
    path: params,
  }),
);
const renaming = ref(false);

/* Ledger retention: days, or null to keep the evidence forever. */
const canEditRetention = computed(() => can({ environment: ["update"] }));
const settingsOptions = getEnvironmentSettingsOptions({
  path: params,
});
const { data: settings, error: settingsError } = useQuery(settingsOptions);
// The oldest event the ledger still returns: the page that starts at the earliest time begins there (the retention floor
// applies). A failed read only hides the link.
const { data: oldestPage } = useQuery(
  listLedgerEventsOptions({
    path: { environmentId: env.environmentId },
    query: { atTime: "1970-01-01T00:00:00Z", limit: 1 },
  }),
);
const oldestSeq = computed(() => oldestPage.value?.events[0]?.seq ?? null);
/** Section the URL hash named (`#keys`): scrolled to once, when the page content is on screen. */
let scrolledHash = "";
watch(
  [
    () => route.hash,
    () => env.pending.value,
    () => settings.value !== undefined || settingsError.value !== null,
  ],
  async ([hash, pending, ready]) => {
    if (hash === "") scrolledHash = "";
    if (pending || !ready || hash === "" || hash === scrolledHash) return;
    scrolledHash = hash;
    await nextTick();
    goTo(decodeURIComponent(hash.slice(1)));
  },
  { immediate: true },
);
const updateSettings = useMutation(updateEnvironmentSettingsMutation());
const renameEnvironment = useMutation(renameEnvironmentMutation());
const deleteEnvironment = useMutation(deleteEnvironmentMutation());
const savingRetention = ref(false);

async function saveRetention(days: number | null): Promise<void> {
  savingRetention.value = true;
  try {
    await updateSettings.mutateAsync({
      path: params,
      body: { ledgerRetentionDays: days },
    });
    toast.success("Ledger retention saved.");
    await queryClient.invalidateQueries({ queryKey: settingsOptions.queryKey });
  } catch (e) {
    toast.error(errorMessage(e, "Could not save the ledger retention."));
  } finally {
    savingRetention.value = false;
  }
}

async function rename(name: string): Promise<void> {
  renaming.value = true;
  try {
    await renameEnvironment.mutateAsync({ path: params, body: { name } });
    toast.success("Environment renamed.");
    await env.reloadEnvironments();
  } catch (e) {
    toast.error(errorMessage(e, "Could not rename the environment."));
  } finally {
    renaming.value = false;
  }
}

const { deleting, remove } = useConfirmedDelete({
  request: () => deleteEnvironment.mutateAsync({ path: params }),
  label: "Environment",
  scope: "environment",
  cancelHint: "from the project page",
  open: deleteOpen,
  then: async () => {
    await router.push(`/projects/${encodeURIComponent(env.projectId)}`);
    await queryClient.invalidateQueries();
  },
});
</script>

<template>
  <EnvironmentBoundary :env="env">
    <EdgePage>
      <ViewHeader title="Settings" />
      <div class="flex-1">
        <p
          v-if="settingsError"
          class="border-b border-destructive/40 px-3.5 py-3 text-sm text-destructive"
          data-testid="ledger-settings-error"
          role="alert"
        >
          {{
            errorMessage(settingsError, "Could not load the ledger retention.")
          }}
        </p>
        <SettingsSection
          v-else-if="settings"
          title="Ledger"
          data-testid="ledger-settings"
        >
          <LedgerRetention
            :slug="env.environment.value?.slug ?? ''"
            :days="settings.ledgerRetentionDays"
            :oldest-seq="oldestSeq"
            :can-edit="canEditRetention"
            :saving="savingRetention"
            @save="saveRetention"
          />
        </SettingsSection>
        <RenameForm
          v-if="canManage"
          scope="environment"
          :name="env.environmentName.value"
          :renaming="renaming"
          @rename="rename"
        />
        <EnvironmentKeys :env="env" />
        <DangerZone
          v-if="now !== null"
          v-model:open="deleteOpen"
          scope="environment"
          :name="env.environmentName.value"
          :impact="impact ?? null"
          :now="now"
          :can-manage="canManage"
          :deleting="deleting"
          @delete="remove"
        />
      </div>
    </EdgePage>
  </EnvironmentBoundary>
</template>
