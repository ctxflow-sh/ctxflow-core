<script setup lang="ts">
/** The "I agree to the Terms" checkbox of the sign-in and invitation forms, with its inline warning. */
import { Checkbox } from "@/components/ui/checkbox";
import { Label } from "@/components/ui/label";

defineProps<{
  termsUrl: string;
  /** Empty: the label links only the terms. */
  privacyUrl: string;
  disabled?: boolean;
  /** The user tried to continue without accepting: show the warning. */
  warning?: boolean;
}>();

const accepted = defineModel<boolean>({ default: false });
const TERMS_ID = "login-terms";
const TERMS_ERROR_ID = "login-terms-error";
</script>

<template>
  <div class="pt-1">
    <Label
      :for="TERMS_ID"
      class="min-h-6 items-start gap-3 py-1 text-xs font-normal leading-relaxed text-muted-foreground"
    >
      <Checkbox
        :id="TERMS_ID"
        v-model="accepted"
        class="mt-0.5"
        data-testid="login-terms-checkbox"
        :disabled="disabled"
        :aria-invalid="warning"
        :aria-describedby="warning ? TERMS_ERROR_ID : undefined"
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
      v-if="warning"
      :id="TERMS_ERROR_ID"
      data-testid="login-terms-error"
      class="mt-1 text-xs text-destructive"
    >
      Accept the terms to continue.
    </p>
  </div>
</template>
