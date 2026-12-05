<script setup lang="ts">
/** Settings of the active organization: rename (owner and admin). Delete arrives with T4. */
import { toast } from "vue-sonner";
import OrgSettings from "@/components/app/OrgSettings.vue";
import type { DeleteImpact } from "@/lib/account-data";
import { errorMessage } from "@/lib/errors";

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

// Deleting the organization is not available yet (T4): the zone shows a placeholder impact.
const impact: DeleteImpact = {
  projects: 0,
  environments: 0,
  spans: 0,
  activeApiKeys: 0,
  lastIngestAt: null,
};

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
</script>

<template>
  <OrgSettings
    v-if="organization && now !== null"
    :name="organization.name"
    :member-count="organization.members.length"
    :impact="impact"
    :now="now"
    :can-manage="can({ organization: ['update'] })"
    :can-delete="false"
    :renaming="renaming"
    @rename="rename"
  />
</template>
