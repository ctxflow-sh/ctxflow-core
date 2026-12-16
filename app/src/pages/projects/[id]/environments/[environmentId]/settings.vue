<script setup lang="ts">
/** Settings of an environment: ledger retention, rename and delete (owner and admin). */
import { useMutation, useQuery, useQueryClient } from "@tanstack/vue-query";
import { useTitle } from "@vueuse/core";
import { computed, ref } from "vue";
import { useRouter } from "vue-router";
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
import { errorMessage } from "@/lib/errors";
import { orpc } from "@/lib/orpc";
import EdgePage from "@/components/app/EdgePage.vue";
import SettingsSection from "@/components/views/SettingsSection.vue";
import ViewHeader from "@/components/views/ViewHeader.vue";

/** Section index shown from `lg`: the ids are on the sections below. */
const NAV = [
  { id: "ledger", label: "Ledger", destructive: false },
  { id: "name", label: "Name", destructive: false },
  { id: "danger", label: "Danger zone", destructive: true },
] as const;
/** Scrolls to a section; a plain hash link would go through the router. */
function goTo(id: string): void {
  document.getElementById(id)?.scrollIntoView({ block: "start" });
}

const env = useEnvironmentView();
useTitle(() => `Settings · ${env.environmentName.value} · ctxflow`);

const { can } = useOrgRole();
const now = useClientNow();
const queryClient = useQueryClient();
const router = useRouter();
const params = { projectId: env.projectId, environmentId: env.environmentId };
const canManage = computed(() => can({ environment: ["delete"] }));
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
            v-for="l in NAV"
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
            title="Ledger"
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
            scope="environment"
            :name="env.environmentName.value"
            :renaming="renaming"
            @rename="rename"
          />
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
      </div>
    </EdgePage>
  </EnvironmentBoundary>
</template>
