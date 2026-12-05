<script setup lang="ts">
/** Settings of the active organization: rename (owner and admin) and delete (owner). */
import { toast } from "vue-sonner";
import OrgSettings from "@/components/app/OrgSettings.vue";
import { errorMessage } from "@/lib/errors";
import type { DeleteOrganizationResult } from "#shared/purge";

useHead({ title: "Organization · ctxflow" });

const { can } = useOrgRole();
const { refresh: refreshOrganizations } = useOrganizations();
const now = useClientNow();

// Better Auth client calls are browser-only, so this loads after hydration.
const { data: organization, refresh } = useAsyncData(
  "organization-settings",
  async () => {
    const { data } = await useAuthClient().organization.getFullOrganization();
    return data;
  },
  { server: false },
);

const canDelete = computed(() => can({ organization: ["delete"] }));
const { impact, open: confirmOpen } = useDeleteImpact(
  "/api/organization/delete-impact",
  canDelete,
);

const renaming = ref(false);
async function rename(name: string): Promise<void> {
  renaming.value = true;
  const { error } = await useAuthClient().organization.update({
    data: { name },
  });
  renaming.value = false;
  if (error) {
    toast.error(errorMessage(error, "Could not rename the organization."));
    return;
  }
  toast.success("Organization renamed.");
  await Promise.all([refresh(), refreshOrganizations()]);
}

const deleting = ref(false);
async function remove(): Promise<void> {
  deleting.value = true;
  try {
    const result = await $fetch<DeleteOrganizationResult>("/api/organization", {
      method: "DELETE",
    });
    confirmOpen.value = false;
    useActiveEnvironment().clear();
    toast.success(
      `Organization deleted. Its data is erased for good in ${result.graceDays} days.`,
    );
    await loadSession();
    await navigateTo(
      result.activeOrganizationId === null ? "/onboarding" : "/projects",
    );
    await refreshNuxtData();
  } catch (e) {
    toast.error(errorMessage(e, "Could not delete the organization."));
  } finally {
    deleting.value = false;
  }
}
</script>

<template>
  <OrgSettings
    v-if="organization && now !== null"
    v-model:open="confirmOpen"
    :name="organization.name"
    :member-count="organization.members.length"
    :impact="impact ?? null"
    :now="now"
    :can-manage="can({ organization: ['update'] })"
    :can-delete="canDelete"
    :renaming="renaming"
    :deleting="deleting"
    @rename="rename"
    @delete="remove"
  />
</template>
