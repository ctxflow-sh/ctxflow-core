<script setup lang="ts">
/** Sign-in route: magic link, Google and GitHub through Better Auth (ADR-004). */
import LoginForm from "@/components/auth/LoginForm.vue";
import { safeNext } from "@/lib/safe-next";

definePageMeta({ layout: "auth" });
useHead({ title: "Sign in · ctxflow" });

const route = useRoute();
const { data: providers } = await useFetch("/api/auth-providers");

const next = computed(() => safeNext(route.query.next));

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
    :error="error"
    :sent="sent"
    :pending="pending"
    :google-enabled="providers?.google ?? false"
    :github-enabled="providers?.github ?? false"
    @magic-link="onMagicLink"
    @google="onSocial('google')"
    @github="onSocial('github')"
  />
</template>
