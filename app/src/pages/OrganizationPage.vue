<script setup lang="ts">
/** Settings of the active organization: rename (owner and admin) and delete (owner). */
import { useQueryClient } from "@tanstack/vue-query";
import { useTitle } from "@vueuse/core";
import { computed, ref } from "vue";
import { useRouter } from "vue-router";
import { toast } from "vue-sonner";
import OrgSettings from "@/components/app/OrgSettings.vue";
import QueryState from "@/components/app/QueryState.vue";
import {
  deleteOrganization,
  updateOrganization,
} from "@/generated/api/sdk.gen";
import { useClientNow } from "@/composables/useClientNow";
import { useConfirmedDelete } from "@/composables/useConfirmedDelete";
import { useDeleteImpact } from "@/composables/useDeleteImpact";
import { useFullOrganization } from "@/composables/useFullOrganization";
import { useOrganizationChange } from "@/composables/useOrganizationChange";
import { useOrgRole } from "@/composables/useOrgRole";
import { errorMessage } from "@/lib/errors";
import { getOrganizationDeleteImpactOptions } from "@/generated/api/@tanstack/vue-query.gen";

useTitle("Organization · ctxflow");

const router = useRouter();
const queryClient = useQueryClient();
const afterOrganizationChange = useOrganizationChange();
const { can } = useOrgRole();
const now = useClientNow();

const query = useFullOrganization();
const organization = computed(() => query.data.value ?? null);

const canDelete = computed(() => can({ organization: ["delete"] }));
const { impact, open: confirmOpen } = useDeleteImpact(
  getOrganizationDeleteImpactOptions(),
);

const renaming = ref(false);
async function rename(name: string): Promise<void> {
  renaming.value = true;
  try {
    const { error } = await updateOrganization({
      body: { data: { name } },
    });
    if (error) {
      toast.error(errorMessage(error, "Could not rename the organization."));
      return;
    }
    toast.success("Organization renamed.");
    await Promise.all([
      queryClient.invalidateQueries({ queryKey: ["full-organization"] }),
      queryClient.invalidateQueries({ queryKey: ["organizations"] }),
    ]);
  } finally {
    renaming.value = false;
  }
}

const { deleting, remove } = useConfirmedDelete({
  request: () => deleteOrganization({ throwOnError: true }).then((r) => r.data),
  label: "Organization",
  scope: "organization",
  cancelHint: "from the organization menu or the setup page",
  open: confirmOpen,
  then: async (result) => {
    await afterOrganizationChange();
    await router.push(
      result.activeOrganizationId === null ? "/onboarding" : "/projects",
    );
  },
});
</script>

<template>
  <QueryState
    page
    :pending="query.isPending.value || now === null"
    :error="query.error.value"
    @retry="query.refetch()"
  >
    <OrgSettings
      v-if="organization && now !== null"
      v-model:open="confirmOpen"
      :name="organization.name"
      :member-count="organization.members.length"
      :impact="impact ?? null"
      :now="now"
      :can-manage="can({ organization: ['update'] })"
      :can-delete="canDelete"
      :can-read-sso="can({ sso: ['read'] })"
      :renaming="renaming"
      :deleting="deleting"
      @rename="rename"
      @delete="remove"
    />
  </QueryState>
</template>
