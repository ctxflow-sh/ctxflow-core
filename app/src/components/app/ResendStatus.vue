<script setup lang="ts">
/** How mailing the confirmation link again went; nothing before it was asked. The caller sets the text size. */
import type { useResendVerification } from "@/composables/useResendVerification";

defineProps<{
  state: ReturnType<typeof useResendVerification>["state"]["value"];
}>();
</script>

<template>
  <span
    v-if="state === 'sent'"
    role="status"
    class="text-muted-foreground"
    data-testid="verify-sent"
    >Sent.</span
  >
  <span
    v-else-if="state === 'failed'"
    role="status"
    class="text-destructive"
    data-testid="verify-failed"
    >Could not send it. Try again in a minute.</span
  >
</template>
