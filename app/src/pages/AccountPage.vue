<script setup lang="ts">
/** The signed-in account: change its password, or delete it (confirmed by a link sent to the user's email). */
import { useQuery } from "@tanstack/vue-query";
import { useTitle } from "@vueuse/core";
import { computed, ref, watch } from "vue";
import { toast } from "vue-sonner";
import AccountSettings from "@/components/app/AccountSettings.vue";
import EdgePage from "@/components/app/EdgePage.vue";
import SettingsSkeleton from "@/components/app/SettingsSkeleton.vue";
import { Button } from "@/components/ui/button";
import {
  changePassword as changePasswordRequest,
  requestAccountDelete,
} from "@/generated/api/sdk.gen";
import { useClientNow } from "@/composables/useClientNow";
import { useSession } from "@/composables/useSession";
import { absoluteAppUrl } from "@/lib/app-url";
import { ApiError, errorMessage } from "@/lib/errors";
import {
  getAccountDeleteImpactOptions,
  getPasswordStatusOptions,
} from "@/generated/api/@tanstack/vue-query.gen";

useTitle("Account · ctxflow");

const session = useSession();
const now = useClientNow();
const email = computed(() => session.value?.user.email ?? "");

// `blockedBy` decides at once whether the button is on; opening the dialog reads it again.
const { data, error, refetch } = useQuery(getAccountDeleteImpactOptions());
const confirmOpen = ref(false);
watch(confirmOpen, (isOpen) => {
  if (isOpen) void refetch();
});

// The card shows only when password sign-in is on and this account has a password (the server says).
const { data: password, refetch: refetchPassword } = useQuery(
  getPasswordStatusOptions(),
);
const canChangePassword = computed(
  () => password.value?.enabled === true && password.value.set,
);
const changingPassword = ref(false);
const passwordError = ref<string | undefined>(undefined);
/** Remounts the card after a change, which clears its fields. */
const passwordVersion = ref(0);

/** What the user reads for a refusal of the password change (error code of the server). */
const PASSWORD_ERRORS: Readonly<Record<string, string>> = {
  INVALID_PASSWORD: "The current password is not correct.",
  PASSWORD_UNCHANGED: "Choose a password different from the current one.",
};

/** Changes the password and signs the other sessions of the user out. */
async function changePassword(current: string, next: string): Promise<void> {
  changingPassword.value = true;
  passwordError.value = undefined;
  const { error } = await changePasswordRequest({
    body: { currentPassword: current, newPassword: next },
  });
  changingPassword.value = false;
  if (error) {
    passwordError.value =
      PASSWORD_ERRORS[error instanceof ApiError ? error.code : ""] ??
      "Could not change the password.";
    return;
  }
  passwordVersion.value += 1;
  toast.success("Password updated.");
  void refetchPassword();
}

const deleting = ref(false);
/** Asks for the confirmation email; the account goes when the user opens its link. */
async function requestDelete(): Promise<void> {
  deleting.value = true;
  const { error } = await requestAccountDelete({
    body: { callbackURL: absoluteAppUrl("/login") },
  });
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
    :password-version="passwordVersion"
    :email="email"
    :email-unverified="session?.user.emailVerified === false"
    :impact="data.impact"
    :now="now"
    :blocked-by="data.blockedBy"
    :active-organization-id="session?.session.activeOrganizationId"
    :deleting="deleting"
    :can-change-password="canChangePassword"
    :changing-password="changingPassword"
    :password-error="passwordError"
    @delete="requestDelete"
    @change-password="changePassword"
  />
  <EdgePage v-else-if="error" data-testid="account-error">
    <div class="flex flex-col items-start gap-3 px-3.5 py-4">
      <p role="alert" class="text-sm text-destructive">
        {{ errorMessage(error, "Could not load the account.") }}
      </p>
      <Button variant="outline" data-testid="account-retry" @click="refetch()"
        >Retry</Button
      >
    </div>
  </EdgePage>
  <SettingsSkeleton v-else />
</template>
