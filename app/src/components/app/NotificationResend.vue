<script setup lang="ts">
/** The button of `email.unverified`: mails the confirmation link again and says how it went. */
import { Button } from "@/components/ui/button";
import { useResendVerification } from "@/composables/useResendVerification";

const { pending, state, resend } = useResendVerification();
</script>

<template>
  <span class="contents">
    <Button
      size="sm"
      variant="outline"
      class="h-6 px-2 text-xs"
      data-testid="notification-resend"
      :disabled="pending"
      @click="resend"
    >
      Resend
    </Button>
    <span
      v-if="state === 'sent'"
      role="status"
      class="text-xs text-muted-foreground"
      data-testid="verify-sent"
      >Sent.</span
    >
    <span
      v-else-if="state === 'failed'"
      role="status"
      class="text-xs text-destructive"
      data-testid="verify-failed"
      >Could not send it. Try again in a minute.</span
    >
  </span>
</template>
