<script setup lang="ts">
/**
 * Sign-up card (presentational). Google and GitHub, then a form with the name, the email and, when the instance
 * allows it, a password; without a password the form mails a link. Closed instances show only a card that says so.
 * The parent wires the events to the auth backend and sets `pending`, `error` and `sent`.
 */
import { computed, ref, watch } from "vue";
import { RouterLink } from "vue-router";
import AuthAlert from "@/components/auth/AuthAlert.vue";
import AuthCard from "@/components/auth/AuthCard.vue";
import PasswordField from "@/components/auth/PasswordField.vue";
import SocialButtons from "@/components/auth/SocialButtons.vue";
import TermsCheckbox from "@/components/auth/TermsCheckbox.vue";
import { Button } from "@/components/ui/button";
import { focusId, useAccountFields } from "@/composables/useAccountFields";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Separator } from "@/components/ui/separator";
import { emailError } from "@/lib/validation";
import { PASSWORD_MIN_LENGTH } from "#shared/instance";

type RegisterErrorCode =
  | "failed"
  | "email_failed"
  | "rate_limited"
  | "expired"
  | "signup_closed"
  | "unverified_email"
  | "load_failed";

const props = withDefaults(
  defineProps<{
    /** Anyone may create an account. False: the card says sign-up is closed. */
    signupOpen?: boolean;
    googleEnabled?: boolean;
    githubEnabled?: boolean;
    /** The form asks for a password and creates the account with it. */
    passwordSignup?: boolean;
    /** Without a password the form mails a link: offered only when the instance enables it. */
    magicLinkEnabled?: boolean;
    /** An auth request is in flight: every CTA is disabled. */
    pending?: boolean;
    /** Error code from the auth flow; never shown verbatim. */
    error?: string;
    /** The request went through: which message to show. */
    sent?: "link" | "password";
    /** The email the form starts with (`?email=`). */
    initialEmail?: string;
    /** The user came from a provider that has no account for its email. */
    noAccount?: boolean;
    /** Terms of Service URL. Empty: no acceptance checkbox. */
    termsUrl?: string;
    /** Privacy Policy URL. Empty: the label links only the terms. */
    privacyUrl?: string;
    /** The query the link to /login carries (the `next` of the page). */
    loginQuery?: Record<string, string>;
  }>(),
  {
    signupOpen: false,
    googleEnabled: false,
    githubEnabled: false,
    passwordSignup: false,
    magicLinkEnabled: false,
    pending: false,
    error: undefined,
    sent: undefined,
    initialEmail: "",
    noAccount: false,
    termsUrl: "",
    privacyUrl: "",
    loginQuery: () => ({}),
  },
);

/** The terms are accepted. Only meaningful (and required) when `termsUrl` is set. */
const accepted = defineModel<boolean>("accepted", { default: false });

const emit = defineEmits<{
  google: [];
  github: [];
  magicLink: [name: string, email: string];
  password: [name: string, email: string, password: string];
}>();

const ERROR_MESSAGES: Record<RegisterErrorCode, string> = {
  load_failed: "Could not load the sign-up page. Please reload.",
  failed: "Could not create the account. Please try again.",
  email_failed: "We could not send the email. Please try again in a minute.",
  rate_limited: "Too many requests. Please wait a minute and try again.",
  expired: "This link was already used or has expired. Request a new one.",
  signup_closed:
    "Sign-up is closed on this instance. Ask an administrator to invite you.",
  unverified_email:
    "Your email at that provider is not verified. Verify it there, or sign up with an email link.",
};

const NAME_ID = "register-name";
const EMAIL_ID = "register-email";
const PASSWORD_ID = "register-password";
const PASSWORD_HINT_ID = "register-password-hint";
const NAME_ERROR_ID = "register-name-error";
const EMAIL_ERROR_ID = "register-email-error";
const PASSWORD_ERROR_ID = "register-password-error";
const TERMS_ID = "register-terms";

const {
  name,
  email,
  password,
  nameInvalid,
  emailInvalid,
  passwordInvalid,
  passwordLengthError,
  termsWarning,
  creating,
  validate,
} = useAccountFields(accepted, () => props.pending, props.initialEmail);
watch(
  () => props.initialEmail,
  (value) => (email.value = value),
);

const termsRequired = computed(() => props.termsUrl !== "");

/** The user went back from the "sent" message to the form (fields kept). */
const backToForm = ref(false);
const showSent = computed(() => props.sent !== undefined && !backToForm.value);
watch(
  () => props.sent,
  (value) => {
    if (value !== undefined) backToForm.value = false;
  },
);

const hasSocial = computed(() => props.googleEnabled || props.githubEnabled);
const hasForm = computed(() => props.passwordSignup || props.magicLinkEnabled);
const errorMessage = computed(() => {
  if (props.error === undefined) return undefined;
  return props.error in ERROR_MESSAGES
    ? ERROR_MESSAGES[props.error as RegisterErrorCode]
    : ERROR_MESSAGES.failed;
});

/** True when the terms are accepted (or not required); otherwise shows the warning and focuses the checkbox. */
function ensureTerms(): boolean {
  if (!termsRequired.value || accepted.value) return true;
  termsWarning.value = true;
  focusId(TERMS_ID);
  return false;
}

function submit(): void {
  if (props.pending) return;
  if (
    !validate(
      { name: NAME_ID, email: EMAIL_ID, password: PASSWORD_ID },
      props.passwordSignup,
    )
  ) {
    return;
  }
  if (!ensureTerms()) return;
  creating.value = true;
  if (props.passwordSignup) {
    emit("password", name.value.trim(), email.value.trim(), password.value);
  } else {
    emit("magicLink", name.value.trim(), email.value.trim());
  }
}

function social(provider: "google" | "github"): void {
  if (!ensureTerms()) return;
  if (provider === "google") emit("google");
  else emit("github");
}
</script>

<template>
  <AuthCard v-if="!signupOpen" data-testid="register-closed">
    <p class="mb-6 text-center text-sm text-muted-foreground">
      Sign-up is closed on this instance. Ask an administrator to invite you.
    </p>
    <RouterLink
      :to="{ path: '/login', query: loginQuery }"
      class="block text-center text-sm text-foreground underline underline-offset-4"
      data-testid="register-to-login"
    >
      Sign in
    </RouterLink>
  </AuthCard>

  <AuthCard v-else data-testid="register-form-card">
    <template #lead>
      <h1 class="text-lg font-semibold tracking-[-0.01em]">
        Create your account
      </h1>
    </template>

    <AuthAlert
      v-if="errorMessage"
      data-testid="register-error"
      :data-error-code="error"
    >
      {{ errorMessage }}
    </AuthAlert>
    <p
      v-else-if="noAccount"
      role="status"
      class="mb-6 rounded-lg border border-border bg-muted px-4 py-3 text-sm"
      data-testid="register-no-account"
    >
      No account for that email yet. Create one below.
    </p>

    <template v-if="hasSocial">
      <SocialButtons
        prefix="register"
        verb="Sign up"
        :google-enabled="googleEnabled"
        :github-enabled="githubEnabled"
        :disabled="pending"
        @google="social('google')"
        @github="social('github')"
      />
      <TermsCheckbox
        v-if="termsRequired && !hasForm"
        v-model="accepted"
        prefix="register"
        :terms-url="termsUrl"
        :privacy-url="privacyUrl"
        :warning="termsWarning"
        :disabled="pending"
        class="mb-6"
      />
      <div v-if="hasForm" class="mb-6 flex items-center gap-3">
        <Separator class="flex-1" />
        <span class="text-xs text-muted-foreground">or</span>
        <Separator class="flex-1" />
      </div>
    </template>

    <p
      v-if="!hasSocial && !hasForm"
      data-testid="register-no-method"
      class="text-center text-sm text-muted-foreground"
    >
      No sign-up method is available on this instance.
    </p>

    <!-- Form and success message share one grid cell: the card keeps its height on success. -->
    <div v-if="hasForm" class="grid">
      <div
        v-if="showSent"
        role="status"
        data-testid="register-sent"
        class="col-start-1 row-start-1 self-center rounded-lg border border-success/30 bg-success/10 px-4 py-3 text-sm text-success"
      >
        <p v-if="sent === 'password'">
          Check your inbox to confirm your email. You can sign in now; some
          actions wait for the confirmation.
        </p>
        <p v-else>
          Check your inbox. We sent a link to finish creating your account.
        </p>
        <Button
          type="button"
          variant="link"
          class="h-auto p-0 text-xs text-success"
          data-testid="register-sent-back"
          @click="backToForm = true"
        >
          Use a different email
        </Button>
      </div>
      <form
        class="col-start-1 row-start-1 space-y-4"
        novalidate
        :class="{ hidden: showSent }"
        :inert="showSent"
        data-testid="register-form"
        @submit.prevent="submit"
      >
        <div class="space-y-1.5">
          <Label :for="NAME_ID">Name</Label>
          <Input
            :id="NAME_ID"
            v-model="name"
            type="text"
            name="name"
            autocomplete="name"
            data-testid="register-name"
            :aria-invalid="nameInvalid"
            :aria-describedby="nameInvalid ? NAME_ERROR_ID : undefined"
            :disabled="pending"
          />
          <p
            v-if="nameInvalid"
            :id="NAME_ERROR_ID"
            role="alert"
            class="text-sm text-destructive"
            data-testid="register-name-error"
          >
            Enter your name.
          </p>
        </div>
        <div class="space-y-1.5">
          <Label :for="EMAIL_ID">Email</Label>
          <Input
            :id="EMAIL_ID"
            v-model="email"
            type="email"
            name="email"
            placeholder="you@example.com"
            autocomplete="username"
            data-testid="register-email"
            :aria-invalid="emailInvalid"
            :aria-describedby="emailInvalid ? EMAIL_ERROR_ID : undefined"
            :disabled="pending"
          />
          <p
            v-if="emailInvalid"
            :id="EMAIL_ERROR_ID"
            role="alert"
            class="text-sm text-destructive"
            data-testid="register-email-error"
          >
            {{ emailError(email.trim()) }}
          </p>
        </div>
        <div v-if="passwordSignup" class="space-y-1.5">
          <Label :for="PASSWORD_ID">Password</Label>
          <PasswordField
            :id="PASSWORD_ID"
            v-model="password"
            testid="register-password"
            autocomplete="new-password"
            :invalid="passwordInvalid"
            :describedby="
              passwordInvalid
                ? `${PASSWORD_HINT_ID} ${PASSWORD_ERROR_ID}`
                : PASSWORD_HINT_ID
            "
            :disabled="pending"
          />
          <p :id="PASSWORD_HINT_ID" class="text-xs text-muted-foreground">
            At least {{ PASSWORD_MIN_LENGTH }} characters.
          </p>
          <p
            v-if="passwordInvalid"
            :id="PASSWORD_ERROR_ID"
            role="alert"
            class="text-sm text-destructive"
            data-testid="register-password-error"
          >
            {{ passwordLengthError }}
          </p>
        </div>
        <TermsCheckbox
          v-if="termsRequired"
          v-model="accepted"
          prefix="register"
          :terms-url="termsUrl"
          :privacy-url="privacyUrl"
          :warning="termsWarning"
          :disabled="pending"
        />
        <Button
          type="submit"
          class="w-full"
          data-testid="register-submit"
          :disabled="pending"
        >
          <template v-if="passwordSignup">
            {{ creating ? "Creating account…" : "Create account" }}
          </template>
          <template v-else>Email me a link</template>
        </Button>
      </form>
    </div>

    <p class="mt-6 text-center text-xs text-muted-foreground">
      Already have an account?
      <RouterLink
        :to="{ path: '/login', query: loginQuery }"
        class="text-foreground underline underline-offset-4"
        data-testid="register-to-login"
      >
        Sign in
      </RouterLink>
    </p>
  </AuthCard>
</template>
