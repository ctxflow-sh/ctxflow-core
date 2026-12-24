<script setup lang="ts">
/** The unconfirmed email of the account: mails the confirmation link again and says how it went. */
import { Button } from "@/components/ui/button";
import SettingsRow from "@/components/views/SettingsRow.vue";
import SettingsSection from "@/components/views/SettingsSection.vue";
import { useResendVerification } from "@/composables/useResendVerification";

const { pending, state, resend } = useResendVerification();
</script>

<template>
  <SettingsSection title="Email" data-testid="account-email">
    <SettingsRow
      label="Email not verified"
      description="Open the confirmation link that was sent to your email."
    >
      <div class="flex flex-wrap items-center gap-x-3 gap-y-1">
        <Button
          variant="outline"
          size="sm"
          data-testid="account-resend-verification"
          :disabled="pending"
          @click="resend"
        >
          Resend verification email
        </Button>
        <p
          v-if="state === 'sent'"
          role="status"
          class="text-sm text-muted-foreground"
          data-testid="verify-sent"
        >
          Sent.
        </p>
        <p
          v-else-if="state === 'failed'"
          role="status"
          class="text-sm text-destructive"
          data-testid="verify-failed"
        >
          Could not send it. Try again in a minute.
        </p>
      </div>
    </SettingsRow>
  </SettingsSection>
</template>
