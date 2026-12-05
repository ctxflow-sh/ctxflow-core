<script setup lang="ts">
/** Settings of an environment: rename and delete (owner and admin). */
import { toast } from "vue-sonner";
import DangerZone from "@/components/app/DangerZone.vue";
import { errorMessage } from "@/lib/errors";
import type { DeleteResult } from "#shared/purge";

const env = await useEnvironmentView();
useHead({ title: () => `Settings · ${env.environmentName} · ctxflow` });

const { can } = useOrgRole();
const now = useClientNow();
const base = `/api/projects/${encodeURIComponent(env.projectId)}/environments/${encodeURIComponent(env.environmentId)}`;
const canManage = computed(() => can({ environment: ["delete"] }));
const { impact, open: deleteOpen } = useDeleteImpact(
  `${base}/delete-impact`,
  canManage,
);
const renaming = ref(false);
const deleting = ref(false);

async function rename(name: string): Promise<void> {
  renaming.value = true;
  try {
    await $fetch(base, { method: "PATCH", body: { name } });
    toast.success("Environment renamed.");
    await refreshNuxtData();
  } catch (e) {
    toast.error(errorMessage(e, "Could not rename the environment."));
  } finally {
    renaming.value = false;
  }
}

async function remove(): Promise<void> {
  deleting.value = true;
  try {
    const result = await $fetch<DeleteResult>(base, { method: "DELETE" });
    deleteOpen.value = false;
    useActiveEnvironment().clear();
    toast.success(
      `Environment deleted. Its data is erased for good in ${result.graceDays} days.`,
    );
    await navigateTo(`/projects/${encodeURIComponent(env.projectId)}`);
    await refreshNuxtData();
  } catch (e) {
    toast.error(errorMessage(e, "Could not delete the environment."));
  } finally {
    deleting.value = false;
  }
}
</script>

<template>
  <div class="mx-auto flex max-w-3xl flex-col gap-4">
    <h1
      class="text-2xl font-semibold tracking-[-0.02em]"
      data-testid="view-title"
    >
      Settings
    </h1>
    <DangerZone
      v-if="now !== null"
      v-model:open="deleteOpen"
      scope="environment"
      :name="env.environmentName"
      :impact="impact ?? null"
      :now="now"
      :can-manage="canManage"
      :renaming="renaming"
      :deleting="deleting"
      @rename="rename"
      @delete="remove"
    />
  </div>
</template>
