<script setup lang="ts">
/**
 * Create-account form of an invitation (presentational): name and password for the invited email,
 * which is shown read-only. The parent creates the account and accepts the invitation.
 */
import { computed, ref, watch } from "vue";
import AuthCard from "@/components/auth/AuthCard.vue";
import PasswordField from "@/components/auth/PasswordField.vue";
import TermsCheckbox from "@/components/auth/TermsCheckbox.vue";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { PASSWORD_MIN_LENGTH } from "#shared/instance";

const TERMS_ID = "invitation-terms";

type JoinErrorCode = "invitation_invalid" | "failed";

const props = withDefaults(
  defineProps<{
    organizationName: string;
    inviterEmail: string;
    role: string;
    /** The email the invitation was sent to. */
    email: string;
    /** The account is being created. */
    pending?: boolean;
    /** Error code of the last attempt. */
    error?: JoinErrorCode;
    /** Terms of Service URL. Empty: no acceptance checkbox. */
    termsUrl?: string;
    privacyUrl?: string;
  }>(),
  { pending: false, error: undefined, termsUrl: "", privacyUrl: "" },
);

const accepted = defineModel<boolean>("accepted", { default: false });
const emit = defineEmits<{
  submit: [name: string, password: string];
  decline: [];
}>();

const ERROR_MESSAGES: Record<JoinErrorCode, string> = {
  invitation_invalid:
    "This invitation is invalid, expired or was sent to another email.",
  failed: "Could not create the account. Please try again.",
};

const name = ref("");
const password = ref("");
const nameMissing = ref(false);
const passwordShort = ref(false);
const termsWarning = ref(false);
watch(name, () => (nameMissing.value = false));
watch(password, () => (passwordShort.value = false));
watch(accepted, (value) => {
  if (value) termsWarning.value = false;
});
const termsRequired = computed(() => props.termsUrl !== "");

function submit(): void {
  if (props.pending) return;
  if (name.value.trim() === "") {
    nameMissing.value = true;
    document.getElementById("invitation-name")?.focus();
    return;
  }
  if (password.value.length < PASSWORD_MIN_LENGTH) {
    passwordShort.value = true;
    document.getElementById("invitation-password")?.focus();
    return;
  }
  if (termsRequired.value && !accepted.value) {
    termsWarning.value = true;
    document.getElementById(TERMS_ID)?.focus();
    return;
  }
  emit("submit", name.value.trim(), password.value);
}
</script>

<template>
  <AuthCard data-testid="invitation-card">
    <h1 class="mb-2 text-center text-lg font-semibold">
      Join {{ organizationName }}
    </h1>
    <p class="mb-6 text-center text-sm text-muted-foreground">
      {{ inviterEmail }} invited you as {{ role }}. Create your account to join.
    </p>
    <div
      v-if="error"
      role="alert"
      data-testid="invitation-error"
      :data-error-code="error"
      class="mb-6 rounded-lg border border-destructive/30 bg-destructive/10 px-4 py-3 text-sm text-destructive"
    >
      {{ ERROR_MESSAGES[error] }}
    </div>
    <form class="space-y-4" novalidate @submit.prevent="submit">
      <div class="space-y-1.5">
        <Label for="invitation-name">Name</Label>
        <Input
          id="invitation-name"
          v-model="name"
          name="name"
          autocomplete="name"
          data-testid="invitation-name"
          :aria-invalid="nameMissing"
          :disabled="pending"
        />
        <p
          v-if="nameMissing"
          role="alert"
          class="text-sm text-destructive"
          data-testid="invitation-name-error"
        >
          Enter your name.
        </p>
      </div>
      <div class="space-y-1.5">
        <Label for="invitation-email">Email</Label>
        <Input
          id="invitation-email"
          type="email"
          name="email"
          autocomplete="username"
          data-testid="invitation-email"
          aria-describedby="invitation-email-help"
          readonly
          aria-readonly="true"
          :model-value="email"
          :disabled="pending"
        />
        <p id="invitation-email-help" class="text-xs text-muted-foreground">
          This is the email the invitation was sent to.
        </p>
      </div>
      <div class="space-y-1.5">
        <Label for="invitation-password">Password</Label>
        <PasswordField
          id="invitation-password"
          v-model="password"
          testid="invitation-password"
          autocomplete="new-password"
          describedby="invitation-password-hint"
          :invalid="passwordShort"
          :disabled="pending"
        />
        <p
          id="invitation-password-hint"
          :class="[
            'text-xs',
            passwordShort ? 'text-destructive' : 'text-muted-foreground',
          ]"
          :role="passwordShort ? 'alert' : undefined"
          data-testid="invitation-password-hint"
        >
          At least {{ PASSWORD_MIN_LENGTH }} characters.
        </p>
      </div>
      <TermsCheckbox
        v-if="termsRequired"
        v-model="accepted"
        prefix="invitation"
        :terms-url="termsUrl"
        :privacy-url="privacyUrl"
        :disabled="pending"
        :warning="termsWarning"
      />
      <Button
        type="submit"
        class="w-full"
        data-testid="invitation-create"
        :disabled="pending"
      >
        {{ pending ? "Creating account…" : "Create account and join" }}
      </Button>
      <Button
        type="button"
        variant="link"
        class="h-auto w-full p-0 text-xs"
        data-testid="invitation-decline"
        :disabled="pending"
        @click="emit('decline')"
      >
        Decline
      </Button>
    </form>
  </AuthCard>
</template>
