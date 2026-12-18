<script setup lang="ts">
/**
 * An organization in its grace period: the banner and the button that cancels the deletion. It has
 * its own page on the bare layout: the organization is never the active one, so nothing of the
 * shell (which reads the active organization) may load until it is restored.
 */
import { useQueryClient } from "@tanstack/vue-query";
import { useTitle } from "@vueuse/core";
import { computed } from "vue";
import { RouterLink, useRoute, useRouter } from "vue-router";
import { toast } from "vue-sonner";
import OrgPendingBanner from "@/components/app/OrgPendingBanner.vue";
import PurgeNowDialog from "@/components/app/PurgeNowDialog.vue";
import { useAuthClient } from "@/composables/useAuthClient";
import { useCancelDeletion } from "@/composables/useCancelDeletion";
import { useClientNow } from "@/composables/useClientNow";
import {
  keepQueries,
  useOrganizationChange,
} from "@/composables/useOrganizationChange";
import { usePendingOrganizations } from "@/composables/usePendingOrganizations";
import { usePurgeNow } from "@/composables/usePurgeNow";
import { useSession } from "@/composables/useSession";
import { errorMessage } from "@/lib/errors";
import { listDeletedOrganizationsQueryKey } from "@/generated/api/@tanstack/vue-query.gen";
import {
  getPendingOrganizationImpact,
  purgeOrganizationNow,
  restoreOrganization,
} from "@/generated/api/sdk.gen";

useTitle("Pending deletion · ctxflow");

const router = useRouter();
const id = String(useRoute().params.id);
const session = useSession();
const queryClient = useQueryClient();
const afterOrganizationChange = useOrganizationChange();
// The list stays as it is until the navigation: a reset would show "not pending deletion" first.
const keepPendingList = keepQueries(listDeletedOrganizationsQueryKey());
const hasActiveOrganization = computed(
  () => session.value?.session.activeOrganizationId != null,
);
const {
  pending: pendingOrganizations,
  loaded: pendingLoaded,
  refresh: refreshPending,
} = usePendingOrganizations();
const organization = computed(() =>
  pendingOrganizations.value.find((o) => o.id === id),
);
const now = useClientNow();
const { restoring, cancel } = useCancelDeletion({
  noun: "organization",
  who: "owners",
});

/* "Delete now": owners only, as the cancel (the list holds only organizations the user owns; the database checks). */
const purgeNow = usePurgeNow({
  noun: "organization",
  who: "owners",
  readImpact: (orgId) =>
    getPendingOrganizationImpact({
      query: { organizationId: orgId },
      throwOnError: true,
    }).then((r) => r.data),
  // Only this page's organization: the purge of another one must not move this page.
  items: () => pendingOrganizations.value.filter((o) => o.id === id),
  refresh: refreshPending,
  // The organization is gone: leave the page the way an organization delete does.
  onGone: async () => {
    await afterOrganizationChange(keepPendingList);
    await router.push(
      hasActiveOrganization.value ? "/projects" : "/onboarding",
    );
  },
});
const purging = computed(() => purgeNow.purging.value.has(id));
function purge(): Promise<void> {
  return purgeNow.confirm(() =>
    purgeOrganizationNow({
      body: { organizationId: id },
      throwOnError: true,
    }).then((r) => r.data),
  );
}

async function cancelDeletion(): Promise<void> {
  const restored = await cancel(id, () =>
    restoreOrganization({
      body: { organizationId: id },
      throwOnError: true,
    }).then((r) => r.data),
  );
  if (!restored) {
    // Gone (404) or past its grace period (409): the list drops it and the banner goes.
    await refreshPending();
    return;
  }
  // Only now can it be the active organization.
  const { error } = await useAuthClient().organization.setActive({
    organizationId: id,
  });
  if (error) {
    toast.error(errorMessage(error, "Could not switch organization."));
    return;
  }
  await afterOrganizationChange(keepPendingList);
  await router.push("/projects");
  // Spared above, so it still lists the organization just restored.
  void queryClient.invalidateQueries({
    queryKey: listDeletedOrganizationsQueryKey(),
  });
}
</script>

<template>
  <section
    class="my-6 flex w-full max-w-lg flex-col gap-4"
    data-testid="org-pending"
  >
    <h1 class="text-2xl font-semibold tracking-[-0.02em]">Organization</h1>
    <OrgPendingBanner
      v-if="organization"
      :name="organization.name"
      :purge-after="organization.purgeAfter"
      :busy="restoring.size > 0"
      can-purge
      :purging="purging"
      @cancel="cancelDeletion"
      @purge="purgeNow.ask({ id, name: organization.name })"
    />
    <p
      v-else-if="pendingLoaded"
      class="text-sm text-muted-foreground"
      data-testid="org-pending-missing"
    >
      This organization is not pending deletion, or only its owners can see it.
    </p>
    <PurgeNowDialog
      v-model:open="purgeNow.open.value"
      noun="organization"
      :name="purgeNow.target.value?.name ?? ''"
      lost="its projects, data and invitations"
      :loading="purgeNow.submitting.value"
      :impact="purgeNow.impact.value"
      :impact-state="purgeNow.impactState.value"
      :now="now"
      @confirm="purge"
    />
    <RouterLink
      v-if="hasActiveOrganization"
      to="/projects"
      class="text-sm text-muted-foreground hover:underline"
      >Back to projects</RouterLink
    >
  </section>
</template>
