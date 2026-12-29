<script setup lang="ts">
/**
 * Sets a new password with the token of a reset link (mailed, or handed over by an administrator or the CLI).
 * Success signs this browser in and opens the app.
 */
import { useQuery, useQueryClient } from "@tanstack/vue-query";
import { useTitle } from "@vueuse/core";
import { computed, ref, useId } from "vue";
import { RouterLink, useRoute, useRouter } from "vue-router";
import AuthAlert from "@/components/auth/AuthAlert.vue";
import AuthCard from "@/components/auth/AuthCard.vue";
import PasswordField from "@/components/auth/PasswordField.vue";
import { Button } from "@/components/ui/button";
import { Label } from "@/components/ui/label";
import { loadSession } from "@/composables/useSession";
import { resetPassword } from "@/generated/api/sdk.gen";
import { showNotice } from "@/lib/notice";
import { errorEnvelopeCode, errorStatus } from "@/lib/errors";
import { authProvidersQueryOptions } from "@/lib/query-client";
import { PASSWORD_MAX_LENGTH, PASSWORD_MIN_LENGTH } from "#shared/instance";

useTitle("Set a new password · ctxflow");

const route = useRoute();
const router = useRouter();
const queryClient = useQueryClient();
const { data: providers } = useQuery(authProvidersQueryOptions());

const token = computed(() =>
  typeof route.query.token === "string" ? route.query.token : "",
);
const password = ref("");
const pending = ref(false);
const expired = ref(false);
const failure = ref<string | undefined>(undefined);
const showExpired = computed(() => expired.value || token.value === "");

const passwordId = useId();
const hintId = useId();

async function submit(): Promise<void> {
  if (pending.value) return;
  // Code points, as the server counts them.
  const length = [...password.value].length;
  if (length < PASSWORD_MIN_LENGTH || length > PASSWORD_MAX_LENGTH) {
    failure.value = `Choose a password of ${PASSWORD_MIN_LENGTH} to ${PASSWORD_MAX_LENGTH} characters.`;
    return;
  }
  pending.value = true;
  failure.value = undefined;
  try {
    const { error } = await resetPassword({
      body: { token: token.value, newPassword: password.value },
    });
    if (error === undefined) {
      // The session of the new password is on this browser: whatever was cached belongs to another user.
      queryClient.clear();
      await loadSession();
      await router.push("/");
      showNotice(
        {
          title: "Password updated",
          detail: "Other sessions were signed out.",
          testid: "notice-password-updated",
        },
        router.currentRoute.value.path,
      );
      return;
    }
    if (errorEnvelopeCode(error) === "INVALID_TOKEN") expired.value = true;
    else
      failure.value =
        errorStatus(error) === 429
          ? "Too many requests. Please wait a minute and try again."
          : "We could not set the password. Please try again.";
  } catch {
    failure.value = "We could not set the password. Please try again.";
  } finally {
    pending.value = false;
  }
}
</script>

<template>
  <AuthCard>
    <template #lead>
      <h1 class="text-sm text-muted-foreground">Set a new password</h1>
    </template>
    <div v-if="showExpired" data-testid="reset-expired-card">
      <AuthAlert data-testid="reset-expired">
        This link has expired or was already used.
      </AuthAlert>
      <RouterLink
        v-if="providers?.passwordReset"
        to="/forgot-password"
        class="block text-center text-sm underline-offset-4 hover:underline"
        data-testid="reset-request-new"
      >
        Request a new link
      </RouterLink>
      <p
        v-else-if="providers !== undefined"
        class="text-center text-sm text-muted-foreground"
        data-testid="reset-ask-admin"
      >
        Ask an administrator for a new link.
      </p>
    </div>
    <form
      v-else
      novalidate
      class="space-y-3"
      data-testid="reset-form"
      @submit.prevent="submit"
    >
      <AuthAlert v-if="failure" data-testid="reset-error">
        {{ failure }}
      </AuthAlert>
      <Label :for="passwordId" class="text-sm">New password</Label>
      <PasswordField
        :id="passwordId"
        v-model="password"
        testid="reset-password"
        autocomplete="new-password"
        :describedby="hintId"
        :disabled="pending"
      />
      <p :id="hintId" class="text-xs text-muted-foreground">
        At least {{ PASSWORD_MIN_LENGTH }} characters.
      </p>
      <Button
        type="submit"
        class="w-full"
        data-testid="reset-submit"
        :disabled="pending || password === ''"
      >
        Set new password
      </Button>
    </form>
  </AuthCard>
</template>
