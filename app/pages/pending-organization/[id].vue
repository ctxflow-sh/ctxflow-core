<script setup lang="ts">
/**
 * An organization in its grace period: the banner and the button that cancels the deletion. It has
 * its own page on the bare layout: the organization is never the active one, so nothing of the
 * shell (which reads the active organization) may load until it is restored.
 */
import { toast } from "vue-sonner";
import OrgPendingBanner from "@/components/app/OrgPendingBanner.vue";
import PurgeNowDialog from "@/components/app/PurgeNowDialog.vue";
import { errorMessage } from "@/lib/errors";
import type { PurgeNowResult, RestoreResult } from "#shared/purge";

definePageMeta({ layout: "auth" });
useHead({ title: "Pending deletion · ctxflow" });

const id = String(useRoute().params.id);
const session = useSession();
const hasActiveOrganization = computed(
  () => session.value?.session.activeOrganizationId != null,
);
const { refresh: refreshOrganizations } = useOrganizations();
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
  impactUrl: (orgId) =>
    `/api/organization/pending-impact?organizationId=${encodeURIComponent(orgId)}`,
  // Only this page's organization: the purge of another one must not move this page.
  items: () => pendingOrganizations.value.filter((o) => o.id === id),
  refresh: refreshPending,
  // The organization is gone: leave the page the way an organization delete does.
  onGone: async () => {
    await loadSession();
    await refreshOrganizations();
    await navigateTo(hasActiveOrganization.value ? "/projects" : "/onboarding");
    await refreshNuxtData();
  },
});
const purging = computed(() => purgeNow.purging.value.has(id));
function purge(): Promise<void> {
  return purgeNow.confirm(() =>
    $fetch<PurgeNowResult>("/api/organization/purge", {
      method: "POST",
      body: { organizationId: id },
    }),
  );
}

async function cancelDeletion(): Promise<void> {
  const restored = await cancel(id, () =>
    $fetch<RestoreResult>("/api/organization/restore", {
      method: "POST",
      body: { organizationId: id },
    }),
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
  useActiveEnvironment().clear();
  await loadSession();
  await refreshOrganizations();
  await navigateTo("/projects");
  // The list is read again after the page changes: before, it would show "not pending" for a moment.
  await Promise.all([refreshNuxtData(), refreshPending()]);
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
    <NuxtLink
      v-if="hasActiveOrganization"
      to="/projects"
      class="text-sm text-muted-foreground hover:underline"
      >Back to projects</NuxtLink
    >
  </section>
</template>
