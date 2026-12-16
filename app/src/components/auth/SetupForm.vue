<script setup lang="ts">
/**
 * First-visit setup card: the first administrator of an empty instance. Same card as `LoginForm`.
 * Presentational: `submit` carries the validated fields; the parent sends the request and sets
 * `pending` and `error`. With no instance administrator configured the form is replaced by an alert
 * and a retry button.
 */
import { computed, nextTick, ref, watch } from "vue";
import { RouterLink } from "vue-router";
import PasswordField from "@/components/auth/PasswordField.vue";
import TermsCheckbox from "@/components/auth/TermsCheckbox.vue";
import CtxflowLockup from "@/components/brand/CtxflowLockup.vue";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { emailError, requiredError } from "@/lib/validation";
import { PASSWORD_MAX_LENGTH, PASSWORD_MIN_LENGTH } from "#shared/instance";

type SetupErrorCode = "not_instance_admin" | "already_set_up" | "failed";

const props = withDefaults(
  defineProps<{
    /** At least one instance administrator is configured on the server. */
    adminConfigured?: boolean;
    /** The request is in flight: the fields and the button are disabled. */
    pending?: boolean;
    /** Why the last request failed; never shown verbatim. */
    error?: string;
    /** Terms of Service URL. Empty: no acceptance checkbox. */
    termsUrl?: string;
    /** Privacy Policy URL. Empty: the label links only the terms. */
    privacyUrl?: string;
  }>(),
  {
    adminConfigured: true,
    pending: false,
    error: undefined,
    termsUrl: "",
    privacyUrl: "",
  },
);

const accepted = defineModel<boolean>("accepted", { default: false });

const emit = defineEmits<{
  submit: [name: string, email: string, password: string];
  retry: [];
}>();

const ERROR_MESSAGES: Record<SetupErrorCode, string> = {
  not_instance_admin:
    "This email is not listed as an instance administrator. Use an email from the server configuration.",
  already_set_up: "This instance is already set up. Sign in instead.",
  failed: "Could not create the account. Please try again.",
};

const NAME_ID = "setup-name";
const EMAIL_ID = "setup-email";
const PASSWORD_ID = "setup-password";
const PASSWORD_HINT_ID = "setup-password-hint";
const NAME_ERROR_ID = "setup-name-error";
const EMAIL_ERROR_ID = "setup-email-error";
const PASSWORD_ERROR_ID = "setup-password-error";
const TERMS_ID = "setup-terms";

const name = ref("");
const email = ref("");
const password = ref("");

/** Shown after a submit with an invalid field; each clears when the user types in it again. */
const nameInvalid = ref(false);
const emailInvalid = ref(false);
const passwordInvalid = ref(false);
watch(name, () => (nameInvalid.value = false));
watch(email, () => (emailInvalid.value = false));
watch(password, () => (passwordInvalid.value = false));

const termsRequired = computed(() => props.termsUrl !== "");
const termsWarning = ref(false);
watch(accepted, (value) => {
  if (value) termsWarning.value = false;
});
/** The submit was sent and its request is in flight ("Creating account…"). */
const creating = ref(false);
watch(
  () => props.pending,
  (value) => {
    if (!value) creating.value = false;
  },
);

const errorMessage = computed(() => {
  if (props.error === undefined) return undefined;
  return props.error in ERROR_MESSAGES
    ? ERROR_MESSAGES[props.error as SetupErrorCode]
    : ERROR_MESSAGES.failed;
});

// A refused email stays in the field and gets the focus so it can be corrected.
watch(
  () => props.error,
  (code) => {
    if (code === "not_instance_admin") {
      void nextTick(() => document.getElementById(EMAIL_ID)?.focus());
    }
  },
);

const passwordLengthError = computed(() =>
  password.value.length >= PASSWORD_MIN_LENGTH &&
  password.value.length <= PASSWORD_MAX_LENGTH
    ? null
    : `Use ${PASSWORD_MIN_LENGTH} to ${PASSWORD_MAX_LENGTH} characters.`,
);

function focus(id: string): void {
  document.getElementById(id)?.focus();
}

function submit(): void {
  if (props.pending) return;
  if (requiredError(name.value.trim(), "your name") !== null) {
    nameInvalid.value = true;
    focus(NAME_ID);
    return;
  }
  if (emailError(email.value.trim()) !== null) {
    emailInvalid.value = true;
    focus(EMAIL_ID);
    return;
  }
  if (passwordLengthError.value !== null) {
    passwordInvalid.value = true;
    focus(PASSWORD_ID);
    return;
  }
  if (termsRequired.value && !accepted.value) {
    termsWarning.value = true;
    focus(TERMS_ID);
    return;
  }
  creating.value = true;
  emit("submit", name.value.trim(), email.value.trim(), password.value);
}
</script>

<template>
  <div
    data-testid="setup-form"
    class="w-full max-w-sm rounded-xl border border-border bg-card p-8 shadow-[0_18px_48px_rgba(0,0,0,.55)]"
  >
    <div class="mb-8 flex flex-col items-center gap-4">
      <CtxflowLockup :size="22" />
      <div class="space-y-1 text-center">
        <h1 class="text-lg font-semibold tracking-[-0.01em]">
          Set up your instance
        </h1>
        <p class="text-sm text-muted-foreground">
          Create the first administrator account.
        </p>
      </div>
    </div>

    <div
      v-if="!adminConfigured"
      role="alert"
      data-testid="setup-no-admin"
      class="space-y-3 rounded-lg border border-destructive/30 bg-destructive/10 px-4 py-3 text-sm text-destructive"
    >
      <p>
        No instance administrator is configured. Set at least one instance admin
        email in the server configuration, restart the service and reload this
        page.
      </p>
      <Button
        type="button"
        variant="outline"
        class="w-full"
        data-testid="setup-retry"
        :disabled="pending"
        @click="emit('retry')"
      >
        Try again
      </Button>
    </div>

    <template v-else>
      <div
        v-if="errorMessage"
        role="alert"
        data-testid="setup-error"
        :data-error-code="error"
        class="mb-6 rounded-lg border border-destructive/30 bg-destructive/10 px-4 py-3 text-sm text-destructive"
      >
        {{ errorMessage }}
        <template v-if="error === 'already_set_up'">
          <RouterLink
            to="/login"
            class="mt-1 block underline"
            data-testid="setup-to-login"
          >
            Go to sign in
          </RouterLink>
        </template>
      </div>

      <form class="space-y-4" novalidate @submit.prevent="submit">
        <div class="space-y-1.5">
          <Label :for="NAME_ID">Name</Label>
          <Input
            :id="NAME_ID"
            v-model="name"
            type="text"
            name="name"
            autocomplete="name"
            data-testid="setup-name"
            :aria-invalid="nameInvalid"
            :aria-describedby="nameInvalid ? NAME_ERROR_ID : undefined"
            :disabled="pending"
          />
          <p
            v-if="nameInvalid"
            :id="NAME_ERROR_ID"
            role="alert"
            class="text-sm text-destructive"
            data-testid="setup-name-error"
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
            data-testid="setup-email"
            :aria-invalid="emailInvalid"
            :aria-describedby="emailInvalid ? EMAIL_ERROR_ID : undefined"
            :disabled="pending"
          />
          <p
            v-if="emailInvalid"
            :id="EMAIL_ERROR_ID"
            role="alert"
            class="text-sm text-destructive"
            data-testid="setup-email-error"
          >
            {{ emailError(email.trim()) }}
          </p>
        </div>
        <div class="space-y-1.5">
          <Label :for="PASSWORD_ID">Password</Label>
          <PasswordField
            :id="PASSWORD_ID"
            v-model="password"
            testid="setup-password"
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
            data-testid="setup-password-error"
          >
            {{ passwordLengthError }}
          </p>
        </div>
        <TermsCheckbox
          v-if="termsRequired"
          v-model="accepted"
          prefix="setup"
          :terms-url="termsUrl"
          :privacy-url="privacyUrl"
          :warning="termsWarning"
          :disabled="pending"
        />
        <Button
          type="submit"
          class="w-full"
          data-testid="setup-submit"
          :disabled="pending"
        >
          {{ creating ? "Creating account…" : "Create administrator" }}
        </Button>
      </form>
    </template>
  </div>
</template>
