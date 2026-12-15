<script setup lang="ts">
/** The signed-in account: delete it (confirmed by email), confirmed by a link sent to the user's email. */
import { useQuery } from "@tanstack/vue-query";
import { useTitle } from "@vueuse/core";
import { computed, ref, watch } from "vue";
import { toast } from "vue-sonner";
import AccountSettings from "@/components/app/AccountSettings.vue";
import SettingsSkeleton from "@/components/app/SettingsSkeleton.vue";
import { Button } from "@/components/ui/button";
import { useAuthClient } from "@/composables/useAuthClient";
import { useClientNow } from "@/composables/useClientNow";
import { useSession } from "@/composables/useSession";
import { errorMessage } from "@/lib/errors";
import { orpc } from "@/lib/orpc";

useTitle("Account · ctxflow");

const session = useSession();
const now = useClientNow();
const email = computed(() => session.value?.user.email ?? "");

// `blockedBy` decides at once whether the button is on; opening the dialog reads it again.
const { data, error, refetch } = useQuery(
  orpc.org.account.deleteImpact.queryOptions(),
);
const confirmOpen = ref(false);
watch(confirmOpen, (isOpen) => {
  if (isOpen) void refetch();
});

const deleting = ref(false);
/** Asks for the confirmation email; the account goes when the user opens its link. */
async function requestDelete(): Promise<void> {
  deleting.value = true;
  const { error } = await useAuthClient().deleteUser({ callbackURL: "/login" });
  deleting.value = false;
  if (error) {
    toast.error(errorMessage(error, "Could not start the account deletion."));
    void refetch();
    return;
  }
  confirmOpen.value = false;
  toast.success(`We sent a confirmation link to ${email.value}.`);
}
</script>

<template>
  <AccountSettings
    v-if="data && now !== null"
    v-model:open="confirmOpen"
    :email="email"
    :impact="data.impact"
    :now="now"
    :blocked-by="data.blockedBy"
    :active-organization-id="session?.session.activeOrganizationId"
    :deleting="deleting"
    @delete="requestDelete"
  />
  <section
    v-else-if="error"
    class="mx-auto flex max-w-3xl flex-col items-start gap-3"
    data-testid="account-error"
  >
    <p role="alert" class="text-sm text-destructive">
      {{ errorMessage(error, "Could not load the account.") }}
    </p>
    <Button variant="outline" data-testid="account-retry" @click="refetch()"
      >Retry</Button
    >
  </section>
  <SettingsSkeleton v-else />
</template>
