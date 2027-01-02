<script setup lang="ts">
/**
 * Login screen (presentational). Social providers, password and magic link, with the
 * in-flight, error and "link sent" states. The form follows the enabled methods: password
 * (email + password), magic link (one email field), or both (password, with the link as a
 * secondary action). The parent wires the events to the auth backend.
 */
import { computed, nextTick, ref, watch } from "vue";
import AuthAlert from "@/components/auth/AuthAlert.vue";
import SuccessNotice from "@/components/app/SuccessNotice.vue";
import AuthCard from "@/components/auth/AuthCard.vue";
import PasswordField from "@/components/auth/PasswordField.vue";
import SocialButtons from "@/components/auth/SocialButtons.vue";
import TermsCheckbox from "@/components/auth/TermsCheckbox.vue";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Separator } from "@/components/ui/separator";
import { useTermsCheck } from "@/composables/useTermsCheck";
import { emailError } from "@/lib/validation";
import { RouterLink } from "vue-router";

type LoginErrorCode =
  | "cancelled"
  | "failed"
  | "email_failed"
  | "forbidden"
  | "rate_limited"
  | "expired"
  | "unverified_email"
  | "signup_closed"
  | "no_account"
  | "invalid_credentials"
  | "load_failed"
  | "sso_failed"
  | "sso_email_not_covered"
  | "sso_not_available";

const props = withDefaults(
  defineProps<{
    googleEnabled?: boolean;
    githubEnabled?: boolean;
    /** "Continue with SSO", which takes the work email of the email field. */
    ssoEnabled?: boolean;
    /** Email and password fields, with "Sign in". */
    passwordEnabled?: boolean;
    /** "Forgot password?" is offered only when the instance can mail a reset link. */
    passwordResetEnabled?: boolean;
    /** The email link is offered only when the instance enables magic link. */
    magicLinkEnabled?: boolean;
    /** An auth request is in flight: every CTA is disabled. */
    pending?: boolean;
    /** Error code from the auth flow; never shown verbatim. */
    error?: string;
    /** The magic link was sent. */
    sent?: boolean;
    /** Terms of Service URL. Set only where signing in may create the account (the invitation page); empty: no checkbox. */
    termsUrl?: string;
    /** Privacy Policy URL. Empty: the label links only the terms. */
    privacyUrl?: string;
    /** Anyone may create an account on this instance: the card links to /register. */
    signupOpen?: boolean;
    /** The query the link to /register carries (the `next` of the page). */
    registerQuery?: Record<string, string>;
    /** Organization of the invitation that led here: the page says the user signs in to join it. */
    joinOrganization?: string;
    /** The email the form is for (an invitation's): shown read-only, never typed. */
    fixedEmail?: string;
    /** A success notice shown above the form (the email was just confirmed). */
    notice?: { title: string; detail?: string; testid: string };
    /** An email the field starts with; unlike `fixedEmail`, the person may change it. */
    prefillEmail?: string;
    /** The line under the logo ("Sign in to continue"). */
    showLead?: boolean;
  }>(),
  {
    googleEnabled: false,
    githubEnabled: false,
    ssoEnabled: false,
    passwordEnabled: false,
    passwordResetEnabled: false,
    magicLinkEnabled: false,
    pending: false,
    error: undefined,
    sent: false,
    termsUrl: "",
    privacyUrl: "",
    signupOpen: false,
    registerQuery: () => ({}),
    joinOrganization: undefined,
    fixedEmail: undefined,
    notice: undefined,
    prefillEmail: undefined,
    showLead: true,
  },
);

/** The terms are accepted. Only meaningful (and required for the email link and the providers) when `termsUrl` is set. */
const accepted = defineModel<boolean>("accepted", { default: false });

const emit = defineEmits<{
  google: [];
  github: [];
  sso: [email: string];
  magicLink: [email: string];
  password: [email: string, password: string];
}>();

const ERROR_MESSAGES: Record<LoginErrorCode, string> = {
  load_failed: "Could not load the sign-in page. Please reload.",
  cancelled: "Sign-in was cancelled. Please try again.",
  failed: "Sign-in failed. Please try again.",
  email_failed:
    "We could not send the sign-in email. Please try again in a minute.",
  forbidden:
    "Sign-in is not allowed from this URL. Open the app at its configured address.",
  expired:
    "This sign-in link was already used or has expired. Request a new one.",
  rate_limited:
    "Too many sign-in requests. Please wait a minute and try again.",
  unverified_email:
    "Your email at that provider is not verified. Verify it there, or sign in with an email link.",
  signup_closed:
    "Sign-up is closed on this instance. Ask an administrator to invite you.",
  no_account: "No account for that email.",
  invalid_credentials: "Email or password is not correct.",
  sso_failed:
    "Your identity provider did not sign you in. Try again or contact your administrator.",
  sso_email_not_covered:
    "This email is not covered by your organization's single sign-on.",
  sso_not_available: "Single sign-on is not set up for this email domain.",
};

const email = ref(props.fixedEmail ?? props.prefillEmail ?? "");
const hasSocial = computed(
  () => props.googleEnabled || props.githubEnabled || props.ssoEnabled,
);
/** Whether the page has anything to sign in with. */
const hasMethod = computed(
  () => hasSocial.value || props.magicLinkEnabled || props.passwordEnabled,
);
/** The email field is there for the password form, the email link and single sign-on. */
const hasEmailForm = computed(
  () => props.passwordEnabled || props.magicLinkEnabled || props.ssoEnabled,
);
const errorMessage = computed(() => {
  if (props.error === undefined) return undefined;
  return props.error in ERROR_MESSAGES
    ? ERROR_MESSAGES[props.error as LoginErrorCode]
    : "Something went wrong during sign-in. Please try again.";
});
const EMAIL_ID = "magic-link-email";
const TERMS_ID = "login-terms";
const termsRequired = computed(() => props.termsUrl !== "");
const PASSWORD_ID = "login-password";
const PASSWORD_ERROR_ID = "login-password-error";
const canSend = computed(() => email.value.trim() !== "" && !props.pending);
/** Shown after a submit with an invalid email; cleared when the user types again. */
const emailInvalid = ref(false);
const EMAIL_ERROR_ID = "login-email-error";
/** What to say instead of the usual check of the address. */
const emailHint = ref<string>();
watch(email, () => (emailInvalid.value = false));

const password = ref("");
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

const { termsWarning, ensureTerms } = useTermsCheck(
  accepted,
  () => termsRequired.value,
  TERMS_ID,
);

/** True when the email is valid; otherwise shows the inline error (or `hint`) and focuses the field. */
function ensureEmail(hint?: string): boolean {
  if (emailError(email.value.trim()) === null) return true;
  emailHint.value = hint;
  emailInvalid.value = true;
  document.getElementById(EMAIL_ID)?.focus();
  return false;
}

/** Sends the sign-in link to the email typed (the password is ignored). */
function sendLink(): void {
  if (!canSend.value) return;
  if (ensureEmail() && ensureTerms()) emit("magicLink", email.value.trim());
}

function social(provider: "google" | "github"): void {
  if (!ensureTerms()) return;
  if (provider === "google") emit("google");
  else emit("github");
}

/** Single sign-on goes by the domain of the work email. */
function signInWithSso(): void {
  if (ensureEmail("Enter your work email to continue with SSO.")) {
    emit("sso", email.value.trim());
  }
}

function submit(): void {
  if (!props.passwordEnabled) {
    if (props.magicLinkEnabled) sendLink();
    else signInWithSso();
    return;
  }
  if (!canSend.value || !ensureEmail()) return;
  if (password.value === "") {
    passwordMissing.value = true;
    document.getElementById(PASSWORD_ID)?.focus();
    return;
  }
  signingIn.value = true;
  emit("password", email.value.trim(), password.value);
}
</script>

<template>
  <AuthCard data-testid="login-form">
    <template #lead>
      <p
        v-if="showLead"
        class="text-sm text-muted-foreground"
        data-testid="login-lead"
      >
        {{
          joinOrganization
            ? `Sign in to join ${joinOrganization}`
            : "Sign in to continue"
        }}
      </p>
    </template>

    <SuccessNotice
      v-if="notice"
      variant="block"
      :title="notice.title"
      :detail="notice.detail"
      :testid="notice.testid"
    />

    <AuthAlert
      v-if="errorMessage"
      data-testid="login-error"
      :data-error-code="error"
    >
      {{ errorMessage }}
    </AuthAlert>

    <template v-if="hasSocial">
      <SocialButtons
        prefix="login"
        verb="Continue"
        :google-enabled="googleEnabled"
        :github-enabled="githubEnabled"
        :sso-enabled="ssoEnabled"
        :disabled="pending"
        @google="social('google')"
        @github="social('github')"
        @sso="signInWithSso"
      />
      <TermsCheckbox
        v-if="termsRequired && !hasEmailForm"
        v-model="accepted"
        prefix="login"
        :terms-url="termsUrl"
        :privacy-url="privacyUrl"
        :warning="termsWarning"
        :disabled="pending"
        class="mb-6"
      />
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
        :class="{ hidden: showSent }"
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
          :readonly="fixedEmail !== undefined"
          :aria-readonly="fixedEmail !== undefined"
          :disabled="pending"
        />
        <p
          v-if="hasEmailForm && emailInvalid"
          :id="EMAIL_ERROR_ID"
          role="alert"
          class="text-sm text-destructive"
          data-testid="login-email-error"
        >
          {{ emailHint ?? emailError(email.trim()) }}
        </p>
        <template v-if="passwordEnabled">
          <Label :for="PASSWORD_ID" class="sr-only">Password</Label>
          <PasswordField
            :id="PASSWORD_ID"
            v-model="password"
            testid="login-password"
            placeholder="Password"
            autocomplete="current-password"
            :invalid="passwordMissing"
            :describedby="passwordMissing ? PASSWORD_ERROR_ID : undefined"
            :disabled="pending"
          />
          <p
            v-if="passwordMissing"
            :id="PASSWORD_ERROR_ID"
            role="alert"
            class="text-sm text-destructive"
            data-testid="login-password-error"
          >
            Enter your password.
          </p>
          <div v-if="passwordResetEnabled" class="text-right">
            <RouterLink
              to="/forgot-password"
              class="text-xs text-muted-foreground underline-offset-4 hover:underline"
              data-testid="login-forgot"
            >
              Forgot password?
            </RouterLink>
          </div>
        </template>
        <TermsCheckbox
          v-if="termsRequired"
          v-model="accepted"
          prefix="login"
          :terms-url="termsUrl"
          :privacy-url="privacyUrl"
          :warning="termsWarning"
          :disabled="pending"
        />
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

    <p v-if="signupOpen" class="mt-6 text-center text-xs text-muted-foreground">
      Don't have an account?
      <RouterLink
        :to="{ path: '/register', query: registerQuery }"
        class="text-foreground underline underline-offset-4"
        data-testid="login-to-register"
      >
        Sign up
      </RouterLink>
    </p>

    <p
      v-if="magicLinkEnabled && !passwordEnabled"
      class="mt-6 text-center text-xs text-muted-foreground"
    >
      Secure, encrypted sign-in. No password required.
    </p>
  </AuthCard>
</template>
