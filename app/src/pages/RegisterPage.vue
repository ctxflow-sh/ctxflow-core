<script setup lang="ts">
/** Sign-up route: creates an account with a password or an email link, or with Google or GitHub, when the instance allows it. */
import { useQuery } from "@tanstack/vue-query";
import { useTitle } from "@vueuse/core";
import { computed, ref } from "vue";
import { useRoute } from "vue-router";
import QueryState from "@/components/app/QueryState.vue";
import RegisterForm from "@/components/auth/RegisterForm.vue";
import {
  requestMagicLink,
  signInWithProvider,
  signUp,
} from "@/generated/api/sdk.gen";
import { useTerms } from "@/composables/useTerms";
import { absoluteAppUrl } from "@/lib/app-url";
import { callbackErrorCode } from "@/lib/callback-error";
import { errorStatus } from "@/lib/errors";
import { authProvidersQueryOptions } from "@/lib/query-client";
import { safeNext } from "@/lib/safe-next";

useTitle("Create your account · ctxflow");

const route = useRoute();
const { data: providers, isPending: providersPending } = useQuery(
  authProvidersQueryOptions(),
);
const {
  pending: legalPending,
  failed: legalFailed,
  termsUrl,
  privacyUrl,
  accepted,
  remember: rememberTerms,
} = useTerms();

const next = computed(() => safeNext(route.query.next));
const nextQuery = computed((): Record<string, string> => {
  const { next } = route.query;
  return typeof next === "string" ? { next } : {};
});
/** This page, with its return target: where a provider or a link sends the user back when it refuses. */
const registerUrl = computed(() =>
  absoluteAppUrl(
    next.value === "/"
      ? "/register"
      : `/register?next=${encodeURIComponent(next.value)}`,
  ),
);
const initialEmail = computed(() =>
  typeof route.query.email === "string" ? route.query.email : "",
);

const pending = ref(false);
const sent = ref<"link" | "password" | undefined>(undefined);
const failure = ref<string | undefined>(undefined);
/** The `?error=` of a callback that came back here. `no_account` is the notice above the form, not an error. */
const error = computed(() => {
  if (legalFailed.value) return "load_failed";
  if (failure.value !== undefined) return failure.value;
  const code = route.query.error;
  if (typeof code !== "string" || code === "no_account") return undefined;
  return callbackErrorCode(code);
});
const noAccount = computed(() => route.query.error === "no_account");

/** Runs an auth request, mapping a failed result to an error code. */
async function run(
  request: () => Promise<{ error?: unknown }>,
  fallback: string,
): Promise<boolean> {
  pending.value = true;
  failure.value = undefined;
  try {
    const result = await request();
    if (result.error === undefined || result.error === null) return true;
    failure.value =
      errorStatus(result.error) === 429 ? "rate_limited" : fallback;
  } catch {
    failure.value = fallback;
  } finally {
    pending.value = false;
  }
  return false;
}

/** Mails the link that finishes the account. */
async function onMagicLink(name: string, email: string): Promise<void> {
  rememberTerms();
  sent.value = undefined;
  if (
    await run(
      () =>
        requestMagicLink({
          body: {
            email,
            name,
            intent: "signup",
            callbackURL: absoluteAppUrl(next.value),
            errorCallbackURL: registerUrl.value,
          },
        }),
      "email_failed",
    )
  ) {
    sent.value = "link";
  }
}

/** Creates the account with a password; it starts unverified and mails the confirmation link. */
async function onPassword(
  name: string,
  email: string,
  password: string,
): Promise<void> {
  rememberTerms();
  sent.value = undefined;
  if (await run(() => signUp({ body: { name, email, password } }), "failed")) {
    sent.value = "password";
  }
}

/** Starts the OAuth flow of a configured provider, to create the account. */
async function onSocial(provider: "google" | "github"): Promise<void> {
  rememberTerms();
  await run(async () => {
    const result = await signInWithProvider({
      body: {
        provider,
        intent: "signup",
        callbackURL: absoluteAppUrl(next.value),
        errorCallbackURL: registerUrl.value,
      },
    });
    if (result.data?.redirect === true) location.assign(result.data.url);
    return result;
  }, "failed");
}
</script>

<template>
  <QueryState :pending="legalPending || providersPending" :error="null">
    <template #loading><span class="sr-only">Loading…</span></template>
    <RegisterForm
      v-model:accepted="accepted"
      :signup-open="providers?.signupOpen ?? false"
      :google-enabled="providers?.google ?? false"
      :github-enabled="providers?.github ?? false"
      :password-signup="providers?.passwordSignup ?? false"
      :magic-link-enabled="providers?.magicLink ?? false"
      :error="error"
      :sent="sent"
      :pending="pending || legalFailed"
      :initial-email="initialEmail"
      :no-account="noAccount"
      :terms-url="termsUrl"
      :privacy-url="privacyUrl"
      :login-query="nextQuery"
      @magic-link="onMagicLink"
      @password="onPassword"
      @google="onSocial('google')"
      @github="onSocial('github')"
    />
  </QueryState>
</template>
