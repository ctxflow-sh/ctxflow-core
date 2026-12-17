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
import { orpc } from "@/lib/orpc";
import EdgePage from "@/components/app/EdgePage.vue";
import SettingsSection from "@/components/views/SettingsSection.vue";
import ViewHeader from "@/components/views/ViewHeader.vue";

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
/** Index links, only for the sections that are shown (same conditions as the template). */
const navLinks = computed(() =>
  [
    {
      id: "settings-ledger",
      label: "Ledger",
      destructive: false,
      shown: settings.value !== undefined && !settingsError.value,
    },
    {
      id: "settings-name",
      label: "Name",
      destructive: false,
      shown: canManage.value,
    },
    {
      id: "keys",
      label: "Keys",
      destructive: false,
      shown: true,
    },
    {
      id: "settings-danger",
      label: "Danger zone",
      destructive: true,
      shown: canManage.value && now.value !== null,
    },
  ].filter((l) => l.shown),
);
const { impact, open: deleteOpen } = useDeleteImpact(
  orpc.projectEnvironments.environments.deleteImpact.queryOptions({
    input: params,
  }),
);
const renaming = ref(false);

/* Ledger retention: days, or null to keep the evidence forever. */
const canEditRetention = computed(() => can({ environment: ["update"] }));
const settingsOptions =
  orpc.projectEnvironments.environments.settings.get.queryOptions({
    input: params,
  });
const { data: settings, error: settingsError } = useQuery(settingsOptions);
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
const updateSettings = useMutation(
  orpc.projectEnvironments.environments.settings.update.mutationOptions(),
);
const renameEnvironment = useMutation(
  orpc.projectEnvironments.environments.rename.mutationOptions(),
);
const deleteEnvironment = useMutation(
  orpc.projectEnvironments.environments.delete.mutationOptions(),
);
const savingRetention = ref(false);

async function saveRetention(days: number | null): Promise<void> {
  savingRetention.value = true;
  try {
    await updateSettings.mutateAsync({ ...params, ledgerRetentionDays: days });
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
    await renameEnvironment.mutateAsync({ ...params, name });
    toast.success("Environment renamed.");
    await env.reloadEnvironments();
  } catch (e) {
    toast.error(errorMessage(e, "Could not rename the environment."));
  } finally {
    renaming.value = false;
  }
}

const { deleting, remove } = useConfirmedDelete({
  request: () => deleteEnvironment.mutateAsync(params),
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
      <div class="flex min-h-0 flex-1">
        <nav
          class="hidden w-[180px] shrink-0 flex-col gap-px border-r border-border p-2 text-[13px] lg:flex"
          aria-label="Sections"
          data-testid="settings-nav"
        >
          <a
            v-for="l in navLinks"
            :key="l.id"
            :href="`#${l.id}`"
            :class="[
              'rounded-md px-2 py-1 hover:bg-accent/40',
              l.destructive ? 'text-destructive' : 'text-foreground',
            ]"
            @click.prevent="goTo(l.id)"
            >{{ l.label }}</a
          >
        </nav>
        <div class="min-w-0 flex-1">
          <p
            v-if="settingsError"
            class="border-b border-destructive/40 px-3.5 py-3 text-sm text-destructive"
            data-testid="ledger-settings-error"
            role="alert"
          >
            {{
              errorMessage(
                settingsError,
                "Could not load the ledger retention.",
              )
            }}
          </p>
          <SettingsSection
            v-else-if="settings"
            id="settings-ledger"
            title="Ledger"
            tabindex="-1"
            class="outline-none"
            data-testid="ledger-settings"
          >
            <LedgerRetention
              :slug="env.environment.value?.slug ?? ''"
              :days="settings.ledgerRetentionDays"
              :can-edit="canEditRetention"
              :saving="savingRetention"
              @save="saveRetention"
            />
          </SettingsSection>
          <RenameForm
            v-if="canManage"
            id="settings-name"
            tabindex="-1"
            class="outline-none"
            scope="environment"
            :name="env.environmentName.value"
            :renaming="renaming"
            @rename="rename"
          />
          <EnvironmentKeys :env="env" />
          <DangerZone
            v-if="now !== null"
            id="settings-danger"
            v-model:open="deleteOpen"
            tabindex="-1"
            class="outline-none"
            scope="environment"
            :name="env.environmentName.value"
            :impact="impact ?? null"
            :now="now"
            :can-manage="canManage"
            :deleting="deleting"
            @delete="remove"
          />
        </div>
      </div>
    </EdgePage>
  </EnvironmentBoundary>
</template>
