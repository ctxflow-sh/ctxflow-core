<script setup lang="ts">
/**
 * Login screen (presentational). Social providers + magic link, with the
 * in-flight, error and "link sent" states. The parent wires the events to the
 * auth backend (ADR-004, decided in M05).
 */
import { computed, ref } from "vue";
import CtxflowLockup from "@/components/brand/CtxflowLockup.vue";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Separator } from "@/components/ui/separator";

type LoginErrorCode =
  | "cancelled"
  | "failed"
  | "email_failed"
  | "rate_limited"
  | "expired"
  | "unverified_email"
  | "load_failed";

const props = withDefaults(
  defineProps<{
    googleEnabled?: boolean;
    githubEnabled?: boolean;
    /** An auth request is in flight: every CTA is disabled. */
    pending?: boolean;
    /** Error code from the auth flow; never shown verbatim. */
    error?: string;
    /** The magic link was sent. */
    sent?: boolean;
    /** Terms of Service URL. Empty: no acceptance checkbox. */
    termsUrl?: string;
    /** Privacy Policy URL. Empty: the label links only the terms. */
    privacyUrl?: string;
  }>(),
  {
    googleEnabled: false,
    githubEnabled: false,
    pending: false,
    error: undefined,
    sent: false,
    termsUrl: "",
    privacyUrl: "",
  },
);

/** The terms are accepted. Only meaningful (and required) when `termsUrl` is set. */
const accepted = defineModel<boolean>("accepted", { default: false });

const emit = defineEmits<{
  google: [];
  github: [];
  magicLink: [email: string];
}>();

const ERROR_MESSAGES: Record<LoginErrorCode, string> = {
  load_failed: "Could not load the sign-in page. Please reload.",
  cancelled: "Sign-in was cancelled. Please try again.",
  failed: "Sign-in failed. Please try again.",
  email_failed:
    "We could not send the sign-in email. Please try again in a minute.",
  expired: "This sign-in link is invalid or has expired. Request a new one.",
  rate_limited:
    "Too many sign-in requests. Please wait a minute and try again.",
  unverified_email:
    "Your email at that provider is not verified. Verify it there, or sign in with an email link.",
};

const email = ref("");
const hasSocial = computed(() => props.googleEnabled || props.githubEnabled);
const errorMessage = computed(() => {
  if (props.error === undefined) return undefined;
  return props.error in ERROR_MESSAGES
    ? ERROR_MESSAGES[props.error as LoginErrorCode]
    : "Something went wrong during sign-in. Please try again.";
});
/** `local@name.tld` shape: no whitespace, one `@`, a dot inside the domain (linear, no regex backtracking). */
function looksLikeEmail(text: string): boolean {
  const [local, domain, ...rest] = text.split("@");
  if (/\s/.test(text) || !local || domain === undefined || rest.length > 0)
    return false;
  return domain.slice(1, -1).includes(".");
}

const termsRequired = computed(() => props.termsUrl !== "");
const termsOk = computed(() => !termsRequired.value || accepted.value);
const canSend = computed(
  () => looksLikeEmail(email.value.trim()) && !props.pending && termsOk.value,
);

function submit(): void {
  if (canSend.value) emit("magicLink", email.value.trim());
}
</script>

<template>
  <div
    data-testid="login-form"
    class="w-full max-w-sm rounded-xl border border-border bg-card p-8 shadow-[0_18px_48px_rgba(0,0,0,.55)]"
  >
    <div class="mb-8 flex flex-col items-center gap-4">
      <CtxflowLockup :size="22" />
      <p class="text-sm text-muted-foreground">Sign in to continue</p>
    </div>

    <div
      v-if="errorMessage"
      role="alert"
      data-testid="login-error"
      :data-error-code="error"
      class="mb-6 rounded-lg border border-destructive/30 bg-destructive/10 px-4 py-3 text-sm text-destructive"
    >
      {{ errorMessage }}
    </div>

    <div
      v-if="sent"
      role="status"
      data-testid="login-sent"
      class="mb-6 rounded-lg border border-success/30 bg-success/10 px-4 py-3 text-sm text-success"
    >
      Check your inbox. We sent a sign-in link to your email.
    </div>

    <div v-if="termsRequired" class="mb-6 flex items-start gap-3">
      <Checkbox
        id="login-terms"
        v-model="accepted"
        class="mt-0.5"
        data-testid="login-terms-checkbox"
        :disabled="pending"
      />
      <Label
        for="login-terms"
        class="text-xs font-normal leading-relaxed text-muted-foreground"
      >
        <span>
          I agree to the
          <a
            :href="termsUrl"
            target="_blank"
            rel="noopener"
            class="text-foreground underline"
            data-testid="login-terms-link"
            @click.stop
            >Terms of Service</a
          >
          <template v-if="privacyUrl !== ''">
            and the
            <a
              :href="privacyUrl"
              target="_blank"
              rel="noopener"
              class="text-foreground underline"
              data-testid="login-privacy-link"
              @click.stop
              >Privacy Policy</a
            ></template
          ></span
        >
      </Label>
    </div>

    <template v-if="hasSocial">
      <div class="mb-6 space-y-3">
        <Button
          v-if="googleEnabled"
          variant="outline"
          class="w-full bg-secondary"
          data-testid="login-google"
          :disabled="pending || !termsOk"
          @click="emit('google')"
        >
          <svg aria-hidden="true" viewBox="0 0 24 24" class="size-4">
            <path
              fill="#4285F4"
              d="M22.56 12.25c0-.78-.07-1.53-.2-2.25H12v4.26h5.92c-.26 1.37-1.04 2.53-2.21 3.31v2.77h3.57c2.08-1.92 3.28-4.74 3.28-8.09z"
            />
            <path
              fill="#34A853"
              d="M12 23c2.97 0 5.46-.98 7.28-2.66l-3.57-2.77c-.98.66-2.23 1.06-3.71 1.06-2.86 0-5.29-1.93-6.16-4.53H2.18v2.84C3.99 20.53 7.7 23 12 23z"
            />
            <path
              fill="#FBBC05"
              d="M5.84 14.09c-.22-.66-.35-1.36-.35-2.09s.13-1.43.35-2.09V7.07H2.18C1.43 8.55 1 10.22 1 12s.43 3.45 1.18 4.93l2.85-2.22.81-.62z"
            />
            <path
              fill="#EA4335"
              d="M12 5.38c1.62 0 3.06.56 4.21 1.64l3.15-3.15C17.45 2.09 14.97 1 12 1 7.7 1 3.99 3.47 2.18 7.07l3.66 2.84c.87-2.6 3.3-4.53 6.16-4.53z"
            />
          </svg>
          Continue with Google
        </Button>
        <Button
          v-if="githubEnabled"
          variant="outline"
          class="w-full bg-secondary"
          data-testid="login-github"
          :disabled="pending || !termsOk"
          @click="emit('github')"
        >
          <svg
            aria-hidden="true"
            viewBox="0 0 24 24"
            fill="currentColor"
            class="size-4"
          >
            <path
              d="M12 2C6.477 2 2 6.484 2 12.017c0 4.425 2.865 8.18 6.839 9.504.5.092.682-.217.682-.483 0-.237-.008-.868-.013-1.703-2.782.605-3.369-1.343-3.369-1.343-.454-1.158-1.11-1.466-1.11-1.466-.908-.62.069-.608.069-.608 1.003.07 1.531 1.032 1.531 1.032.892 1.53 2.341 1.088 2.91.832.092-.647.35-1.088.636-1.338-2.22-.253-4.555-1.113-4.555-4.951 0-1.093.39-1.988 1.029-2.688-.103-.253-.446-1.272.098-2.65 0 0 .84-.27 2.75 1.026A9.564 9.564 0 0112 6.844c.85.004 1.705.115 2.504.337 1.909-1.296 2.747-1.027 2.747-1.027.546 1.379.202 2.398.1 2.651.64.7 1.028 1.595 1.028 2.688 0 3.848-2.339 4.695-4.566 4.943.359.309.678.92.678 1.855 0 1.338-.012 2.419-.012 2.747 0 .268.18.58.688.482A10.019 10.019 0 0022 12.017C22 6.484 17.522 2 12 2z"
            />
          </svg>
          Continue with GitHub
        </Button>
      </div>
      <div class="mb-6 flex items-center gap-3">
        <Separator class="flex-1" />
        <span class="text-xs text-muted-foreground">or</span>
        <Separator class="flex-1" />
      </div>
    </template>

    <form class="space-y-3" @submit.prevent="submit">
      <Label for="magic-link-email" class="sr-only">Email</Label>
      <Input
        id="magic-link-email"
        v-model="email"
        type="email"
        name="email"
        placeholder="you@example.com"
        autocomplete="email"
        data-testid="login-email"
        :disabled="pending"
      />
      <Button
        type="submit"
        class="w-full"
        data-testid="login-magic-link-submit"
        :disabled="!canSend"
      >
        Email me a link
      </Button>
    </form>

    <p class="mt-6 text-center text-xs text-muted-foreground">
      Secure, encrypted sign-in. No password required.
    </p>
  </div>
</template>
