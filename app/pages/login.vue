<script setup lang="ts">
/** Sign-in route: magic link, Google and GitHub through Better Auth (ADR-004). */
import LoginForm from "@/components/auth/LoginForm.vue";
import { safeNext } from "@/lib/safe-next";

definePageMeta({ layout: "auth" });
useHead({ title: "Sign in · ctxflow" });

const route = useRoute();
const { data: providers } = await useFetch("/api/auth-providers");

const { data: legal, error: legalError } = await useFetch("/api/legal");
// Fail closed: without the terms settings the page cannot tell whether acceptance is required.
const legalFailed = computed(() => legalError.value != null);
const termsUrl = legal.value?.termsUrl ?? "";
const privacyUrl = legal.value?.privacyUrl ?? "";
const termsVersion = legal.value?.termsVersion ?? "";

/** localStorage key holding the terms version the user accepted in this browser. */
const TERMS_KEY = "ctxflow-terms-accepted";
const accepted = ref(false);

// Client only: ticked iff the stored version is the configured one.
onMounted(() => {
  try {
    accepted.value =
      termsUrl !== "" && localStorage.getItem(TERMS_KEY) === termsVersion;
  } catch {
    // Storage unavailable (privacy mode): the box starts unticked.
  }
});

/** Remembers the accepted version; a storage failure never blocks sign-in. */
function rememberTerms(): void {
  if (termsUrl === "" || !accepted.value) return;
  try {
    localStorage.setItem(TERMS_KEY, termsVersion);
  } catch {
    // Ignore: the box is just unticked on the next visit.
  }
}

const next = computed(() => safeNext(route.query.next));

/** Organization of the invitation behind `?next=/accept-invitation/<id>`; without it the page stays generic. */
const invitationId = computed(
  () => /^\/accept-invitation\/([A-Za-z0-9_-]{16,64})$/.exec(next.value)?.[1],
);
const { data: invitationPreview } = useFetch<{ organizationName: string }>(
  () => `/api/invitation-preview/${invitationId.value}`,
  {
    key: "login-invitation-preview",
    immediate: invitationId.value !== undefined,
    watch: false,
  },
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
): Promise<boolean> {
  pending.value = true;
  failure.value = undefined;
  try {
    const result = await request();
    if (result.error === null) return true;
    failure.value = result.error.status === 429 ? "rate_limited" : fallback;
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
  <LoginForm
    v-model:accepted="accepted"
    :error="error"
    :sent="sent"
    :pending="pending || legalFailed"
    :terms-url="termsUrl"
    :privacy-url="privacyUrl"
    :google-enabled="providers?.google ?? false"
    :github-enabled="providers?.github ?? false"
    :join-organization="invitationPreview?.organizationName"
    @magic-link="onMagicLink"
    @google="onSocial('google')"
    @github="onSocial('github')"
  />
</template>
