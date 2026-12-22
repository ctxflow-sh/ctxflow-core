<script setup lang="ts">
/** Thin bar at the top of the app for a user whose email is not confirmed yet, with a button to send the link again. */
import { Button } from "@/components/ui/button";
import { useResendVerification } from "@/composables/useResendVerification";

defineProps<{ email: string }>();

const { pending, state, resend } = useResendVerification();
</script>

<template>
  <div
    role="status"
    class="flex min-h-8 flex-wrap items-center gap-x-3 gap-y-0 border-b border-border bg-muted px-4 py-1 text-[13px]"
    data-testid="verify-banner"
  >
    <p class="min-w-0 flex-1">
      Confirm your email: we sent a link to {{ email }}.
    </p>
    <span
      v-if="state === 'sent'"
      class="text-muted-foreground"
      data-testid="verify-sent"
      >Sent.</span
    >
    <span
      v-else-if="state === 'failed'"
      class="text-destructive"
      data-testid="verify-failed"
      >Could not send it. Try again in a minute.</span
    >
    <Button
      size="sm"
      variant="outline"
      class="h-6 px-2 text-xs"
      data-testid="verify-resend"
      :disabled="pending"
      @click="resend"
    >
      Resend
    </Button>
  </div>
</template>
