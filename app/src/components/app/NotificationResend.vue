<script setup lang="ts">
/** The button of `email.unverified`: mails the confirmation link again and says how it went. */
import ResendStatus from "@/components/app/ResendStatus.vue";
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
    <ResendStatus :state="state" class="text-xs" />
  </span>
</template>
