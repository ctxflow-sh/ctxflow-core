<script setup lang="ts">
/**
 * Login screen (presentational). Social providers, password and magic link, with the
 * in-flight, error and "link sent" states. The form follows the enabled methods: password
 * (email + password), magic link (one email field), or both (password, with the link as a
 * secondary action). The parent wires the events to the auth backend.
 */
import { EyeIcon, EyeOffIcon } from "@lucide/vue";
import { computed, nextTick, ref, watch } from "vue";
import CtxflowLockup from "@/components/brand/CtxflowLockup.vue";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Separator } from "@/components/ui/separator";
import { emailError } from "@/lib/validation";

type LoginErrorCode =
  | "cancelled"
  | "failed"
  | "email_failed"
  | "rate_limited"
  | "expired"
  | "unverified_email"
  | "signup_closed"
  | "invalid_credentials"
  | "load_failed";

const props = withDefaults(
  defineProps<{
    googleEnabled?: boolean;
    githubEnabled?: boolean;
    /** Email and password fields, with "Sign in". */
    passwordEnabled?: boolean;
    /** The email link is offered only when the instance enables magic link. */
    magicLinkEnabled?: boolean;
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
    /** Organization of the invitation that led here: the page says the user signs in to join it. */
    joinOrganization?: string;
  }>(),
  {
    googleEnabled: false,
    githubEnabled: false,
    passwordEnabled: false,
    magicLinkEnabled: false,
    pending: false,
    error: undefined,
    sent: false,
    termsUrl: "",
    privacyUrl: "",
    joinOrganization: undefined,
  },
);

/** The terms are accepted. Only meaningful (and required) when `termsUrl` is set. */
const accepted = defineModel<boolean>("accepted", { default: false });

const emit = defineEmits<{
  google: [];
  github: [];
  magicLink: [email: string];
  password: [email: string, password: string];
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
  signup_closed:
    "Sign-up is closed on this instance. Ask an administrator to invite you.",
  invalid_credentials: "Email or password is not correct.",
};

const email = ref("");
const hasSocial = computed(() => props.googleEnabled || props.githubEnabled);
/** Whether the page has anything to sign in with; the terms checkbox serves every method. */
const hasMethod = computed(
  () => hasSocial.value || props.magicLinkEnabled || props.passwordEnabled,
);
/** The email field is there for the password form and for the email link. */
const hasEmailForm = computed(
  () => props.passwordEnabled || props.magicLinkEnabled,
);
const errorMessage = computed(() => {
  if (props.error === undefined) return undefined;
  return props.error in ERROR_MESSAGES
    ? ERROR_MESSAGES[props.error as LoginErrorCode]
    : "Something went wrong during sign-in. Please try again.";
});
const EMAIL_ID = "magic-link-email";
const PASSWORD_ID = "login-password";
const PASSWORD_ERROR_ID = "login-password-error";
const TERMS_ID = "login-terms";
const TERMS_ERROR_ID = "login-terms-error";
const termsRequired = computed(() => props.termsUrl !== "");
const termsOk = computed(() => !termsRequired.value || accepted.value);
const canSend = computed(() => email.value.trim() !== "" && !props.pending);
/** Shown after a submit with an invalid email; cleared when the user types again. */
const emailInvalid = ref(false);
const EMAIL_ERROR_ID = "login-email-error";
watch(email, () => (emailInvalid.value = false));

const password = ref("");
const showPassword = ref(false);
/** Shown after a submit without a password; cleared when the user types again. */
const passwordMissing = ref(false);
watch(password, () => (passwordMissing.value = false));
/** The password form was submitted and its request is in flight ("Signing in…"). */
const signingIn = ref(false);
watch(
  () => props.pending,
  (value) => {
    if (!value) signingIn.value = false;
  },
);

/** The user went back from the "link sent" message to the form (email kept). */
const backToForm = ref(false);
const showSent = computed(() => props.sent && !backToForm.value);
watch(
  () => props.sent,
  (value) => {
    if (value) backToForm.value = false;
  },
);

function useAnotherEmail(): void {
  backToForm.value = true;
  void nextTick(() => document.getElementById(EMAIL_ID)?.focus());
}

/** The user tried to continue without the terms: show the inline warning. */
const termsWarning = ref(false);
watch(accepted, (value) => {
  if (value) termsWarning.value = false;
});

/** True when the terms are accepted; otherwise shows the warning and focuses the checkbox. */
function ensureTerms(): boolean {
  if (termsOk.value) return true;
  termsWarning.value = true;
  document.getElementById(TERMS_ID)?.focus();
  return false;
}

/** True when the email is valid; otherwise shows the inline error and focuses the field. */
function ensureEmail(): boolean {
  if (emailError(email.value.trim()) === null) return true;
  emailInvalid.value = true;
  document.getElementById(EMAIL_ID)?.focus();
  return false;
}

/** Sends the sign-in link to the email typed (the password is ignored). */
function sendLink(): void {
  if (!canSend.value) return;
  if (ensureEmail() && ensureTerms()) emit("magicLink", email.value.trim());
}

function submit(): void {
  if (!props.passwordEnabled) {
    sendLink();
    return;
  }
  if (!canSend.value || !ensureEmail()) return;
  if (password.value === "") {
    passwordMissing.value = true;
    document.getElementById(PASSWORD_ID)?.focus();
    return;
  }
  if (!ensureTerms()) return;
  signingIn.value = true;
  emit("password", email.value.trim(), password.value);
}

function social(provider: "google" | "github"): void {
  if (!ensureTerms()) return;
  if (provider === "google") emit("google");
  else emit("github");
}
</script>

<template>
  <div
    data-testid="login-form"
    class="w-full max-w-sm rounded-xl border border-border bg-card p-8 shadow-[0_18px_48px_rgba(0,0,0,.55)]"
  >
    <div class="mb-8 flex flex-col items-center gap-4">
      <CtxflowLockup :size="22" />
      <p class="text-sm text-muted-foreground" data-testid="login-lead">
        {{
          joinOrganization
            ? `Sign in to join ${joinOrganization}`
            : "Sign in to continue"
        }}
      </p>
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

    <template v-if="hasSocial">
      <div class="mb-6 space-y-3">
        <Button
          v-if="googleEnabled"
          variant="outline"
          class="w-full bg-secondary"
          data-testid="login-google"
          :disabled="pending"
          @click="social('google')"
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
          :disabled="pending"
          @click="social('github')"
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
      <div v-if="hasEmailForm" class="mb-6 flex items-center gap-3">
        <Separator class="flex-1" />
        <span class="text-xs text-muted-foreground">or</span>
        <Separator class="flex-1" />
      </div>
    </template>

    <p
      v-if="!hasMethod"
      data-testid="login-no-method"
      class="text-center text-sm text-muted-foreground"
    >
      No sign-in method is enabled on this instance.
    </p>

    <!-- Form and success message share one grid cell: the card keeps its height on success. -->
    <div v-if="hasMethod" class="grid">
      <div
        v-if="magicLinkEnabled && showSent"
        role="status"
        data-testid="login-sent"
        class="col-start-1 row-start-1 self-center rounded-lg border border-success/30 bg-success/10 px-4 py-3 text-sm text-success"
      >
        <p>Check your inbox. We sent a sign-in link to your email.</p>
        <Button
          type="button"
          variant="link"
          class="h-auto p-0 text-xs text-success"
          data-testid="login-sent-back"
          @click="useAnotherEmail"
        >
          Use a different email
        </Button>
      </div>
      <form
        class="col-start-1 row-start-1 space-y-3"
        novalidate
        :class="{ invisible: showSent }"
        :inert="showSent"
        @submit.prevent="submit"
      >
        <Label v-if="hasEmailForm" :for="EMAIL_ID" class="sr-only">Email</Label>
        <Input
          v-if="hasEmailForm"
          :id="EMAIL_ID"
          v-model="email"
          type="email"
          name="email"
          placeholder="you@example.com"
          :autocomplete="passwordEnabled ? 'username' : 'email'"
          data-testid="login-email"
          :aria-invalid="emailInvalid"
          :aria-describedby="emailInvalid ? EMAIL_ERROR_ID : undefined"
          :disabled="pending"
        />
        <p
          v-if="hasEmailForm && emailInvalid"
          :id="EMAIL_ERROR_ID"
          role="alert"
          class="text-sm text-destructive"
          data-testid="login-email-error"
        >
          {{ emailError(email.trim()) }}
        </p>
        <template v-if="passwordEnabled">
          <Label :for="PASSWORD_ID" class="sr-only">Password</Label>
          <div class="relative">
            <Input
              :id="PASSWORD_ID"
              v-model="password"
              :type="showPassword ? 'text' : 'password'"
              name="password"
              placeholder="Password"
              autocomplete="current-password"
              class="pr-10"
              data-testid="login-password"
              :aria-invalid="passwordMissing"
              :aria-describedby="
                passwordMissing ? PASSWORD_ERROR_ID : undefined
              "
              :disabled="pending"
            />
            <Button
              type="button"
              variant="ghost"
              size="icon"
              class="absolute right-0 top-0 size-9 text-muted-foreground"
              data-testid="login-password-toggle"
              :aria-label="showPassword ? 'Hide password' : 'Show password'"
              :aria-pressed="showPassword"
              :disabled="pending"
              @click="showPassword = !showPassword"
            >
              <EyeOffIcon v-if="showPassword" class="size-4" />
              <EyeIcon v-else class="size-4" />
            </Button>
          </div>
          <p
            v-if="passwordMissing"
            :id="PASSWORD_ERROR_ID"
            role="alert"
            class="text-sm text-destructive"
            data-testid="login-password-error"
          >
            Enter your password.
          </p>
        </template>
        <div v-if="termsRequired" class="pt-1">
          <Label
            :for="TERMS_ID"
            class="min-h-6 items-start gap-3 py-1 text-xs font-normal leading-relaxed text-muted-foreground"
          >
            <Checkbox
              :id="TERMS_ID"
              v-model="accepted"
              class="mt-0.5"
              data-testid="login-terms-checkbox"
              :disabled="pending"
              :aria-invalid="termsWarning"
              :aria-describedby="termsWarning ? TERMS_ERROR_ID : undefined"
            />
            <span>
              I agree to the
              <a
                :href="termsUrl"
                target="_blank"
                rel="noopener noreferrer"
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
                  rel="noopener noreferrer"
                  class="text-foreground underline"
                  data-testid="login-privacy-link"
                  @click.stop
                  >Privacy Policy</a
                ></template
              ></span
            >
          </Label>
          <p
            v-if="termsWarning"
            :id="TERMS_ERROR_ID"
            data-testid="login-terms-error"
            class="mt-1 text-xs text-destructive"
          >
            Accept the terms to continue.
          </p>
        </div>
        <Button
          v-if="passwordEnabled"
          type="submit"
          class="w-full"
          data-testid="login-password-submit"
          :disabled="!canSend"
        >
          {{ signingIn ? "Signing in…" : "Sign in" }}
        </Button>
        <Button
          v-if="passwordEnabled && magicLinkEnabled"
          type="button"
          variant="link"
          class="h-auto w-full p-0 text-xs"
          data-testid="login-magic-link-instead"
          :disabled="!canSend"
          @click="sendLink"
        >
          Email me a sign-in link instead
        </Button>
        <Button
          v-else-if="magicLinkEnabled"
          type="submit"
          class="w-full"
          data-testid="login-magic-link-submit"
          :disabled="!canSend"
        >
          Email me a link
        </Button>
      </form>
    </div>

    <p
      v-if="magicLinkEnabled && !passwordEnabled"
      class="mt-6 text-center text-xs text-muted-foreground"
    >
      Secure, encrypted sign-in. No password required.
    </p>
  </div>
</template>
