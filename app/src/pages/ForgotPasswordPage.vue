<script setup lang="ts">
/** Asks for the email of the account and mails it a link to set a new password. Needs password sign-in and mail on the instance. */
import { useQuery } from "@tanstack/vue-query";
import { useTitle } from "@vueuse/core";
import { ref, watchEffect } from "vue";
import { RouterLink, useRouter } from "vue-router";
import QueryState from "@/components/app/QueryState.vue";
import AuthAlert from "@/components/auth/AuthAlert.vue";
import AuthCard from "@/components/auth/AuthCard.vue";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { requestPasswordReset } from "@/generated/api/sdk.gen";
import { errorStatus } from "@/lib/errors";
import { authProvidersQueryOptions } from "@/lib/query-client";
import { emailError } from "@/lib/validation";

useTitle("Reset your password · ctxflow");

const router = useRouter();
const { data: providers, isPending } = useQuery(authProvidersQueryOptions());
// Without the reset (no password sign-in or no mail) the page has nothing to offer.
watchEffect(() => {
  if (providers.value !== undefined && !providers.value.passwordReset) {
    void router.replace("/login");
  }
});

const email = ref("");
const invalid = ref(false);
const pending = ref(false);
const sent = ref(false);
const failure = ref<string | undefined>(undefined);

async function submit(): Promise<void> {
  if (pending.value) return;
  const value = email.value.trim();
  invalid.value = emailError(value) !== null;
  if (invalid.value) return;
  pending.value = true;
  failure.value = undefined;
  try {
    const { error } = await requestPasswordReset({ body: { email: value } });
    if (error === undefined) sent.value = true;
    else
      failure.value =
        errorStatus(error) === 429
          ? "Too many requests. Please wait a minute and try again."
          : "We could not send the email. Please try again in a minute.";
  } catch {
    failure.value =
      "We could not send the email. Please try again in a minute.";
  } finally {
    pending.value = false;
  }
}
</script>

<template>
  <QueryState :pending="isPending" :error="null">
    <template #loading><span class="sr-only">Loading…</span></template>
    <AuthCard>
      <template #lead>
        <h1 class="text-sm text-muted-foreground">Reset your password</h1>
      </template>
      <div
        v-if="sent"
        role="status"
        data-testid="forgot-sent"
        class="rounded-lg border border-success/30 bg-success/10 px-4 py-3 text-sm text-success"
      >
        If an account exists for that email, we sent a link to reset the
        password. The link expires in 30 minutes and works once.
      </div>
      <form
        v-else
        novalidate
        class="space-y-3"
        data-testid="forgot-form"
        @submit.prevent="submit"
      >
        <AuthAlert v-if="failure" data-testid="forgot-error">
          {{ failure }}
        </AuthAlert>
        <p class="text-sm text-muted-foreground">
          Enter your email and we will send you a link to set a new password.
        </p>
        <Label for="forgot-email" class="sr-only">Email</Label>
        <Input
          id="forgot-email"
          v-model="email"
          type="email"
          name="email"
          placeholder="you@example.com"
          autocomplete="username"
          data-testid="forgot-email"
          :aria-invalid="invalid"
          :disabled="pending"
        />
        <p
          v-if="invalid"
          role="alert"
          class="text-sm text-destructive"
          data-testid="forgot-email-error"
        >
          {{ emailError(email.trim()) }}
        </p>
        <Button
          type="submit"
          class="w-full"
          data-testid="forgot-submit"
          :disabled="pending || email.trim() === ''"
        >
          Send reset link
        </Button>
      </form>
      <RouterLink
        to="/login"
        class="mt-6 block text-center text-xs text-muted-foreground underline-offset-4 hover:underline"
        data-testid="forgot-back"
      >
        Back to sign in
      </RouterLink>
    </AuthCard>
  </QueryState>
</template>
