<script setup lang="ts">
/** Sign-in route: the methods the instance enables (password, magic link, Google, GitHub) through Better Auth. */
import { useQuery } from "@tanstack/vue-query";
import { useTitle } from "@vueuse/core";
import { computed, ref } from "vue";
import { useRoute } from "vue-router";
import QueryState from "@/components/app/QueryState.vue";
import LoginForm from "@/components/auth/LoginForm.vue";
import { useAuthClient } from "@/composables/useAuthClient";
import { useTerms } from "@/composables/useTerms";
import { orpc } from "@/lib/orpc";
import { authProvidersQueryOptions } from "@/lib/query-client";
import { oauthResumePath } from "@/lib/oauth-consent";
import { safeNext } from "@/lib/safe-next";

const props = defineProps<{
  /** The email to sign in as, read-only (an invitation page embeds this form for the invited address). */
  fixedEmail?: string;
  /** Where to go after signing in, instead of `?next`. */
  nextPath?: string;
  /** Inside another page (the invitation): it brings its own heading, title and invitation data. */
  embedded?: boolean;
}>();

if (!props.embedded) useTitle("Sign in · ctxflow");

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

/** `?next`, or the resumption of the authorization request of an app that sent the user to sign in. */
const next = computed(
  () =>
    props.nextPath ??
    (route.query.next === undefined
      ? oauthResumePath(location.search)
      : undefined) ??
    safeNext(route.query.next),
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
    enabled: invitationId.value !== undefined && !props.embedded,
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
        // Absolute, on the origin the SPA is open at: the emailed link points at the server
        // (`BETTER_AUTH_URL`), and in `pnpm dev` that is not the Vite origin the user is on.
        callbackURL: new URL(next.value, location.origin).href,
        errorCallbackURL: new URL("/login", location.origin).href,
      }),
    "email_failed",
    { 403: "forbidden" },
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
      :fixed-email="fixedEmail"
      :show-lead="!embedded"
      @magic-link="onMagicLink"
      @password="onPassword"
      @google="onSocial('google')"
      @github="onSocial('github')"
    />
  </QueryState>
</template>
