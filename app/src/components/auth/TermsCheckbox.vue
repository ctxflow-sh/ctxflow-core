<script setup lang="ts">
/**
 * "I agree to the Terms of Service (and Privacy Policy)" checkbox of the sign-in and setup cards,
 * with the inline warning shown after a try without it. Test ids: `<prefix>-terms-checkbox`,
 * `-link`, `-privacy-link` and `-error`; the checkbox id is `<prefix>-terms`.
 */
import { Checkbox } from "@/components/ui/checkbox";
import { Label } from "@/components/ui/label";

defineProps<{
  prefix: string;
  termsUrl: string;
  /** Empty: the label links only the terms. */
  privacyUrl: string;
  /** Shows the warning under the box. */
  warning: boolean;
  disabled: boolean;
}>();

const accepted = defineModel<boolean>({ required: true });
</script>

<template>
  <div class="pt-1">
    <Label
      :for="`${prefix}-terms`"
      class="min-h-6 items-start gap-3 py-1 text-xs font-normal leading-relaxed text-muted-foreground"
    >
      <Checkbox
        :id="`${prefix}-terms`"
        v-model="accepted"
        class="mt-0.5"
        :data-testid="`${prefix}-terms-checkbox`"
        :disabled="disabled"
        :aria-invalid="warning"
        :aria-describedby="warning ? `${prefix}-terms-error` : undefined"
      />
      <span>
        I agree to the
        <a
          :href="termsUrl"
          target="_blank"
          rel="noopener noreferrer"
          class="text-foreground underline"
          :data-testid="`${prefix}-terms-link`"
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
            :data-testid="`${prefix}-privacy-link`"
            @click.stop
            >Privacy Policy</a
          ></template
        ></span
      >
    </Label>
    <p
      v-if="warning"
      :id="`${prefix}-terms-error`"
      :data-testid="`${prefix}-terms-error`"
      class="mt-1 text-xs text-destructive"
    >
      Accept the terms to continue.
    </p>
  </div>
</template>
