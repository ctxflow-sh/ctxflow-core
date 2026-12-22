<script setup lang="ts">
/**
 * An invitation link. Public: the page decides from what the id shows (`invitationPreview`) and
 * from the session. A new person creates their account here (password sign-in); someone with an
 * account signs in as the invited email; the invited user accepts or declines.
 */
import { useQuery, useQueryClient } from "@tanstack/vue-query";
import { useTitle } from "@vueuse/core";
import { computed, reactive, ref } from "vue";
import { useRoute, useRouter } from "vue-router";
import AuthCard from "@/components/auth/AuthCard.vue";
import InvitationJoinForm from "@/components/auth/InvitationJoinForm.vue";
import { Button } from "@/components/ui/button";
import { useResendVerification } from "@/composables/useResendVerification";
import { useActiveEnvironment } from "@/composables/useActiveEnvironment";
import {
  getInvitationPreview,
  joinWithInvitation,
  signOut as signOutRequest,
} from "@/generated/api/sdk.gen";
import { useAnswerInvitation } from "@/composables/useAnswerInvitation";
import { loadSession, useSession } from "@/composables/useSession";
import { useTerms } from "@/composables/useTerms";
import { abortWindowReads } from "@/composables/useWindowRead";
import LoginPage from "@/pages/LoginPage.vue";
import { errorStatus, isNotFound } from "@/lib/errors";
import { authProvidersQueryOptions } from "@/lib/query-client";

useTitle("Invitation · ctxflow");

const MISSING_TEXT =
  "This invitation is invalid, expired or was sent to another email.";

const router = useRouter();
const queryClient = useQueryClient();
const session = useSession();
const { clear: forgetEnvironment } = useActiveEnvironment();
const invitationId = String(useRoute().params.id);

const {
  data: invitation,
  error: previewError,
  isPending: previewPending,
} = useQuery({
  queryKey: ["invitation", invitationId],
  queryFn: () =>
    getInvitationPreview({
      path: { id: invitationId },
      throwOnError: true,
    }).then((r) => r.data),
  retry: false,
});
const { data: providers, isPending: providersPending } = useQuery(
  authProvidersQueryOptions(),
);
/** Reactive, so the template reads its refs plainly. */
const terms = reactive(useTerms());

const { busy, answer } = useAnswerInvitation();
const resendVerification = useResendVerification();

/** The invitation does not exist (any miss is a 404); another failure is not "invalid". */
const missing = computed(
  () => previewError.value !== null && isNotFound(previewError.value),
);
/** The terms settings matter only to a visitor who has to create an account or sign in. */
const needsTerms = computed(() => session.value === null);
const loading = computed(
  () =>
    previewPending.value ||
    providersPending.value ||
    (needsTerms.value && terms.pending),
);
const signedInEmail = computed(() => session.value?.user.email ?? null);
const forThisUser = computed(
  () =>
    signedInEmail.value !== null &&
    invitation.value !== undefined &&
    signedInEmail.value.toLowerCase() === invitation.value.email.toLowerCase(),
);

const joining = ref(false);
const joinError = ref<"invitation_invalid" | "failed" | undefined>(undefined);
/** The account exists but accepting failed: the signed-in state shows the error. */
const acceptFailed = ref(false);

/** Creates the account from the invitation, then accepts it. */
async function create(name: string, password: string): Promise<void> {
  const current = invitation.value;
  if (current === undefined || joining.value) return;
  terms.remember();
  joining.value = true;
  joinError.value = undefined;
  try {
    await joinWithInvitation({
      body: { name, email: current.email, password, invitationId },
      throwOnError: true,
    });
  } catch (error) {
    joinError.value =
      errorStatus(error) === 403 ? "invitation_invalid" : "failed";
    joining.value = false;
    return;
  }
  // With mail configured the new account is not verified: the server refuses the answer until the email is confirmed.
  const created = await loadSession();
  if (created !== null && !created.user.emailVerified) {
    joining.value = false;
    return;
  }
  const result = await answer(invitationId, true, current.organizationName, {
    quiet: true,
  });
  if (result !== "accepted") {
    acceptFailed.value = true;
    await loadSession();
    joining.value = false;
  }
}

async function respond(accept: boolean): Promise<void> {
  const name = invitation.value?.organizationName ?? "the organization";
  acceptFailed.value = false;
  if ((await answer(invitationId, accept, name)) === "declined") {
    await router.push("/");
  }
}

async function signOut(): Promise<void> {
  const { error } = await signOutRequest();
  if (error) return;
  forgetEnvironment();
  abortWindowReads();
  queryClient.clear();
  session.value = null;
}
</script>

<template>
  <AuthCard v-if="loading" data-testid="invitation-card">
    <span class="sr-only">Loading…</span>
  </AuthCard>
  <AuthCard
    v-else-if="
      (previewError !== null && !missing) || (needsTerms && terms.failed)
    "
    data-testid="invitation-card"
  >
    <p role="alert" class="text-center text-sm text-muted-foreground">
      Could not load the invitation. Please reload.
    </p>
  </AuthCard>
  <AuthCard
    v-else-if="missing || invitation === undefined"
    data-testid="invitation-card"
  >
    <h1 class="sr-only">Invitation</h1>
    <p
      role="alert"
      data-testid="invitation-missing"
      class="text-center text-sm text-muted-foreground"
    >
      {{ MISSING_TEXT }}
    </p>
  </AuthCard>

  <!-- A new person (password sign-in on): the account form. The session does not flip it mid-join. -->
  <InvitationJoinForm
    v-else-if="
      joining ||
      (session === null && !invitation.accountExists && providers?.password)
    "
    v-model:accepted="terms.accepted"
    :organization-name="invitation.organizationName"
    :inviter-email="invitation.inviterEmail"
    :role="invitation.role"
    :email="invitation.email"
    :pending="joining"
    :error="joinError"
    :terms-url="terms.termsUrl"
    :privacy-url="terms.privacyUrl"
    @submit="create"
    @decline="router.push('/')"
  />

  <!-- Signed in as the invited email. -->
  <AuthCard v-else-if="forThisUser" data-testid="invitation-card">
    <h1 class="sr-only">Invitation</h1>
    <p
      v-if="acceptFailed"
      role="alert"
      data-testid="invitation-error"
      data-error-code="accept_failed"
      class="mb-6 rounded-lg border border-destructive/30 bg-destructive/10 px-4 py-3 text-sm text-destructive"
    >
      Your account was created, but joining failed. Try again.
    </p>
    <p class="mb-6 text-center text-sm text-muted-foreground">
      <span class="text-foreground">{{ invitation.inviterEmail }}</span>
      invited you to
      <span class="text-foreground">{{ invitation.organizationName }}</span>
      as <span class="font-mono">{{ invitation.role }}</span>.
    </p>
    <div v-if="session?.user.emailVerified === false" class="space-y-3">
      <p
        role="status"
        class="text-center text-sm"
        data-testid="invitation-verify-required"
      >
        Confirm your email to accept this invitation.
      </p>
      <div class="flex items-center justify-center gap-3">
        <span
          v-if="resendVerification.state.value === 'sent'"
          class="text-xs text-muted-foreground"
          data-testid="verify-sent"
          >Sent.</span
        >
        <span
          v-else-if="resendVerification.state.value === 'failed'"
          class="text-xs text-destructive"
          data-testid="verify-failed"
          >Could not send it. Try again in a minute.</span
        >
        <Button
          variant="outline"
          size="sm"
          data-testid="verify-resend"
          :disabled="resendVerification.pending.value"
          @click="resendVerification.resend()"
          >Resend</Button
        >
      </div>
    </div>
    <div v-else class="flex gap-3">
      <Button
        class="flex-1"
        data-testid="invitation-accept"
        :disabled="busy !== null"
        @click="respond(true)"
        >Accept</Button
      >
      <Button
        variant="outline"
        class="flex-1"
        data-testid="invitation-decline"
        :disabled="busy !== null"
        @click="respond(false)"
        >Decline</Button
      >
    </div>
  </AuthCard>

  <!-- Signed in as someone else. -->
  <AuthCard v-else-if="signedInEmail !== null" data-testid="invitation-card">
    <h1 class="sr-only">Invitation</h1>
    <p
      role="alert"
      data-testid="invitation-missing"
      class="mb-4 text-center text-sm text-muted-foreground"
    >
      {{ MISSING_TEXT }}
    </p>
    <Button
      variant="link"
      class="h-auto w-full p-0 text-xs"
      data-testid="invitation-signout"
      @click="signOut"
      >Sign out</Button
    >
  </AuthCard>

  <!-- Has an account (or password sign-in is off): sign in as the invited email. -->
  <div v-else class="flex w-full max-w-sm flex-col items-center gap-6">
    <div class="text-center" data-testid="invitation-card">
      <h1 class="mb-2 text-lg font-semibold">
        Join {{ invitation.organizationName }}
      </h1>
      <p class="text-sm text-muted-foreground">
        {{ invitation.inviterEmail }} invited you as {{ invitation.role }}. Sign
        in as {{ invitation.email }} to join.
      </p>
    </div>
    <LoginPage
      embedded
      :fixed-email="invitation.email"
      :next-path="`/accept-invitation/${invitationId}`"
    />
  </div>
</template>
