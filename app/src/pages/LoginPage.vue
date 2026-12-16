<script setup lang="ts">
/** Sign-in route: the methods the instance enables (password, magic link, Google, GitHub) through Better Auth. */
import { useQuery } from "@tanstack/vue-query";
import { useTitle } from "@vueuse/core";
import { computed, ref, watch } from "vue";
import { useRoute } from "vue-router";
import QueryState from "@/components/app/QueryState.vue";
import LoginForm from "@/components/auth/LoginForm.vue";
import { useAuthClient } from "@/composables/useAuthClient";
import { orpc } from "@/lib/orpc";
import { oauthResumePath } from "@/lib/oauth-consent";
import { safeNext } from "@/lib/safe-next";

useTitle("Sign in · ctxflow");

const route = useRoute();
const { data: providers, isPending: providersPending } = useQuery(
  orpc.instance.authProviders.get.queryOptions(),
);

const {
  data: legal,
  error: legalError,
  isPending: legalPending,
} = useQuery(orpc.instance.legal.get.queryOptions());
// Fail closed: without the terms settings the page cannot tell whether acceptance is required.
const legalFailed = computed(() => legalError.value != null);
const termsUrl = computed(() => legal.value?.termsUrl ?? "");
const privacyUrl = computed(() => legal.value?.privacyUrl ?? "");
const termsVersion = computed(() => legal.value?.termsVersion ?? "");

/** localStorage key holding the terms version the user accepted in this browser. */
const TERMS_KEY = "ctxflow-terms-accepted";
const accepted = ref(false);

// Ticked iff the stored version is the configured one; read once the terms settings are there.
watch(
  legal,
  () => {
    try {
      accepted.value =
        termsUrl.value !== "" &&
        localStorage.getItem(TERMS_KEY) === termsVersion.value;
    } catch {
      // Storage unavailable (privacy mode): the box starts unticked.
    }
  },
  { immediate: true },
);

/** Remembers the accepted version; a storage failure never blocks sign-in. */
function rememberTerms(): void {
  if (termsUrl.value === "" || !accepted.value) return;
  try {
    localStorage.setItem(TERMS_KEY, termsVersion.value);
  } catch {
    // Ignore: the box is just unticked on the next visit.
  }
}

/** `?next`, or the resumption of the authorization request of an app that sent the user to sign in. */
const next = computed(
  () =>
    (route.query.next === undefined
      ? oauthResumePath(location.search)
      : undefined) ?? safeNext(route.query.next),
);

/** Organization of the invitation behind `?next=/accept-invitation/<id>`; without it the page stays generic. */
const invitationId = computed(
  () => /^\/accept-invitation\/([A-Za-z0-9_-]{16,64})$/.exec(next.value)?.[1],
);
const { data: invitationPreview } = useQuery(
  computed(() => ({
    ...orpc.org.invitationPreview.get.queryOptions({
      input: { id: invitationId.value ?? "" },
    }),
    enabled: invitationId.value !== undefined,
  })),
);
const pending = ref(false);
const sent = ref(false);
const failure = ref<string | undefined>(undefined);
// Callback errors come back as ?error=<CODE>; token errors map to "expired".
const TOKEN_ERRORS = new Set([
  "INVALID_TOKEN",
  "EXPIRED_TOKEN",
  "ATTEMPTS_EXCEEDED",
]);
const OAUTH_UNVERIFIED = new Set([
  "unable_to_create_user",
  "account_not_linked",
]);
const error = computed(() => {
  if (legalFailed.value) return "load_failed";
  if (failure.value !== undefined) return failure.value;
  const code = route.query.error;
  if (typeof code !== "string") return undefined;
  if (TOKEN_ERRORS.has(code)) return "expired";
  // OAuth refused for an unverified provider email: a new user (server/auth) or a link to an
  // existing one (Better Auth).
  return OAUTH_UNVERIFIED.has(code) ? "unverified_email" : code;
});

/** Runs an auth request, mapping a failed result to an error code. */
async function run(
  request: () => Promise<{ error: { status: number } | null }>,
  fallback: string,
  byStatus: Readonly<Record<number, string>> = {},
): Promise<boolean> {
  pending.value = true;
  failure.value = undefined;
  try {
    const result = await request();
    if (result.error === null) return true;
    failure.value =
      result.error.status === 429
        ? "rate_limited"
        : (byStatus[result.error.status] ?? fallback);
  } catch {
    failure.value = fallback;
  } finally {
    pending.value = false;
  }
  return false;
}

async function onMagicLink(email: string): Promise<void> {
  rememberTerms();
  sent.value = false;
  const authClient = useAuthClient();
  sent.value = await run(
    () =>
      authClient.signIn.magicLink({
        email,
        callbackURL: next.value,
        errorCallbackURL: "/login",
      }),
    "email_failed",
  );
}

/** Signs in with email and password; a wrong pair is the one `invalid_credentials` banner, and the session lands the user on `next`. */
async function onPassword(email: string, password: string): Promise<void> {
  rememberTerms();
  const authClient = useAuthClient();
  const signedIn = await run(
    () => authClient.signIn.email({ email, password }),
    "failed",
    { 401: "invalid_credentials" },
  );
  if (signedIn) location.assign(next.value);
}

/** Starts the OAuth flow of a configured social provider. */
async function onSocial(provider: "google" | "github"): Promise<void> {
  rememberTerms();
  const authClient = useAuthClient();
  await run(
    () =>
      authClient.signIn.social({
        provider,
        callbackURL: next.value,
        errorCallbackURL: "/login",
      }),
    "failed",
  );
}
</script>

<template>
  <QueryState :pending="legalPending || providersPending" :error="null">
    <template #loading><span class="sr-only">Loading…</span></template>
    <LoginForm
      v-model:accepted="accepted"
      :error="error"
      :sent="sent"
      :pending="pending || legalFailed"
      :terms-url="termsUrl"
      :privacy-url="privacyUrl"
      :google-enabled="providers?.google ?? false"
      :github-enabled="providers?.github ?? false"
      :password-enabled="providers?.password ?? false"
      :magic-link-enabled="providers?.magicLink ?? false"
      :join-organization="invitationPreview?.organizationName"
      @magic-link="onMagicLink"
      @password="onPassword"
      @google="onSocial('google')"
      @github="onSocial('github')"
    />
  </QueryState>
</template>
