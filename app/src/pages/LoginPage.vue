<script setup lang="ts">
/** Sign-in route: the methods the instance enables (password, magic link, Google, GitHub, single sign-on) through the account routes of the server. */
import { useQuery } from "@tanstack/vue-query";
import { useTitle } from "@vueuse/core";
import { computed, ref, watch } from "vue";
import { useRoute, useRouter } from "vue-router";
import QueryState from "@/components/app/QueryState.vue";
import LoginForm from "@/components/auth/LoginForm.vue";
import {
  requestMagicLink,
  signInWithPassword,
  signInWithProvider,
  signInWithSso,
} from "@/generated/api/sdk.gen";
import { returnPath, useAuthRequest } from "@/composables/useAuthRequest";
import { useTerms } from "@/composables/useTerms";
import { currentNotice } from "@/lib/notice";
import { absoluteAppUrl } from "@/lib/app-url";
import { callbackErrorCode } from "@/lib/callback-error";
import { authProvidersQueryOptions } from "@/lib/query-client";
import { oauthResumePath } from "@/lib/oauth-consent";
import { safeNext } from "@/lib/safe-next";
import { getInvitationPreviewOptions } from "@/generated/api/@tanstack/vue-query.gen";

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
const router = useRouter();
const { data: providers, isPending: providersPending } = useQuery(
  authProvidersQueryOptions(),
);

/** `?next`, or the resumption of the authorization request of an app that sent the user to sign in. */
const next = computed(
  () =>
    props.nextPath ??
    (route.query.next === undefined
      ? oauthResumePath(location.search)
      : undefined) ??
    safeNext(route.query.next),
);

/** The return target as a query, carried to /register (a pending authorization request of an app included). */
const nextQuery = computed((): Record<string, string> =>
  next.value === "/" ? {} : { next: next.value },
);
/** This page, with its return target: where a provider or a link sends the user back when it refuses. */
const loginUrl = computed(() =>
  absoluteAppUrl(returnPath("/login", next.value)),
);

/**
 * Where the invitation page embeds this form, signing in may create the account (the invited address may have none),
 * so the terms are asked here, as on /register. The plain page has none.
 */
const terms = props.embedded ? useTerms() : undefined;

/** Organization of the invitation behind `?next=/accept-invitation/<id>`; without it the page stays generic. */
const invitationId = computed(
  () => /^\/accept-invitation\/([A-Za-z0-9_-]{16,64})$/.exec(next.value)?.[1],
);
const { data: invitationPreview } = useQuery(
  computed(() => ({
    ...getInvitationPreviewOptions({ path: { id: invitationId.value ?? "" } }),
    enabled: invitationId.value !== undefined && !props.embedded,
  })),
);
/**
 * What a magic link or a provider sign-in is for. The invitation page embeds this form for the invited address, which
 * may have no account yet and may create it, so it signs up; `/login` itself never creates an account.
 */
const intent = computed(() => (props.embedded ? "signup" : "signin"));
const { pending, failure, run } = useAuthRequest();
const sent = ref(false);
const error = computed(() => {
  if (failure.value !== undefined) return failure.value;
  const code = route.query.error;
  if (typeof code !== "string") return undefined;
  return callbackErrorCode(code);
});

/** The terms box of the embedded form; unused (never shown) on the plain page. */
const accepted = computed({
  get: () => terms?.accepted.value ?? false,
  set: (value: boolean) => {
    if (terms !== undefined) terms.accepted.value = value;
  },
});

/** The email confirmation told before this page (the link was opened without a session); the plain page only. */
const confirmation = computed(() =>
  !props.embedded && currentNotice.value?.testid === "notice-email-confirmed"
    ? currentNotice.value
    : null,
);
/** The block of the login card: the same news, with the next step. */
const cardNotice = {
  title: "Email confirmed.",
  detail: "Your account is ready.",
  testid: "notice-email-confirmed",
};

/** A provider that has no account for its email sends the user to sign up with that email. */
watch(
  [() => route.query, providers],
  () => {
    const { error: code, email } = route.query;
    if (
      props.embedded ||
      code !== "no_account" ||
      typeof email !== "string" ||
      providers.value?.signupOpen !== true
    ) {
      return;
    }
    void router.replace({
      path: "/register",
      query: { email, error: "no_account", ...nextQuery.value },
    });
  },
  { immediate: true },
);

async function onMagicLink(email: string): Promise<void> {
  terms?.remember();
  sent.value = false;
  sent.value = await run(
    () =>
      requestMagicLink({
        body: {
          email,
          callbackURL: absoluteAppUrl(next.value),
          errorCallbackURL: loginUrl.value,
          intent: intent.value,
        },
      }),
    "email_failed",
    { 403: "forbidden" },
  );
}

/** Signs in with email and password; a wrong pair is the one `invalid_credentials` banner, and the session lands the user on `next`. */
async function onPassword(email: string, password: string): Promise<void> {
  const signedIn = await run(
    () => signInWithPassword({ body: { email, password } }),
    "failed",
    { 401: "invalid_credentials" },
  );
  if (signedIn) location.assign(next.value);
}

/** Starts the OAuth flow of a configured social provider. */
async function onSocial(provider: "google" | "github"): Promise<void> {
  terms?.remember();
  await run(async () => {
    const result = await signInWithProvider({
      body: {
        provider,
        callbackURL: absoluteAppUrl(next.value),
        errorCallbackURL: loginUrl.value,
        intent: intent.value,
      },
    });
    if (result.data?.redirect === true) location.assign(result.data.url);
    return result;
  }, "failed");
}

/** Sends the person to the identity provider of the organization that owns the domain of the email. */
async function onSso(email: string): Promise<void> {
  let refused: string | undefined;
  const started = await run(async () => {
    const result = await signInWithSso({
      body: {
        email,
        callbackURL: absoluteAppUrl(next.value),
        errorCallbackURL: loginUrl.value,
      },
    });
    if (result.data !== undefined) location.assign(result.data.url);
    refused = result.error?.code;
    return result;
  }, "sso_failed");
  // The domain has no single sign-on: none verified, no enabled connection, or the feature is off.
  if (
    !started &&
    (refused === "SSO_NOT_AVAILABLE" || refused === "LICENSE_REQUIRED")
  ) {
    failure.value = "sso_not_available";
  }
}
</script>

<template>
  <QueryState
    :pending="providersPending || (terms?.pending.value ?? false)"
    :error="null"
  >
    <template #loading><span class="sr-only">Loading…</span></template>
    <LoginForm
      v-model:accepted="accepted"
      :error="terms?.failed.value ? 'load_failed' : error"
      :sent="sent"
      :pending="pending || (terms?.failed.value ?? false)"
      :terms-url="terms?.termsUrl.value ?? ''"
      :privacy-url="terms?.privacyUrl.value ?? ''"
      :signup-open="!embedded && (providers?.signupOpen ?? false)"
      :register-query="nextQuery"
      :google-enabled="providers?.google ?? false"
      :github-enabled="providers?.github ?? false"
      :sso-enabled="!embedded && (providers?.sso ?? false)"
      :password-enabled="providers?.password ?? false"
      :password-reset-enabled="providers?.passwordReset ?? false"
      :magic-link-enabled="providers?.magicLink ?? false"
      :join-organization="invitationPreview?.organizationName"
      :fixed-email="fixedEmail"
      :prefill-email="confirmation?.email"
      :notice="confirmation ? cardNotice : undefined"
      :show-lead="!embedded"
      @magic-link="onMagicLink"
      @password="onPassword"
      @google="onSocial('google')"
      @github="onSocial('github')"
      @sso="onSso"
    />
  </QueryState>
</template>
