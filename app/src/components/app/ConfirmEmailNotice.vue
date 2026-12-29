<script setup lang="ts">
/**
 * Before the first organization: the server refuses to create one while the email is not confirmed, on an instance
 * that can send mail. Says so from the start and mails the link again. While it shows, coming back to the window
 * reads the session again, so it goes away once the email is confirmed elsewhere.
 */
import { useQuery } from "@tanstack/vue-query";
import { useEventListener } from "@vueuse/core";
import { computed } from "vue";
import ResendStatus from "@/components/app/ResendStatus.vue";
import { Button } from "@/components/ui/button";
import { useResendVerification } from "@/composables/useResendVerification";
import { loadSession, useSession } from "@/composables/useSession";
import { authProvidersQueryOptions } from "@/lib/query-client";

const session = useSession();
const { data: providers } = useQuery(authProvidersQueryOptions());
const applies = computed(
  () =>
    session.value?.user.emailVerified === false &&
    providers.value?.mail === true,
);
const { pending, state, resend } = useResendVerification();
useEventListener("focus", () => {
  if (applies.value) void loadSession();
});
</script>

<template>
  <div
    v-if="applies"
    class="flex flex-col items-start gap-2 rounded-lg border border-primary/40 px-4 py-3 text-sm"
    data-testid="confirm-email-notice"
  >
    <p class="min-w-0 break-words">
      Confirm your email first. We sent a link to
      <span class="font-medium">{{ session?.user.email }}</span>.
    </p>
    <div class="flex flex-wrap items-center gap-x-3 gap-y-1">
      <Button
        type="button"
        variant="outline"
        size="sm"
        data-testid="confirm-email-resend"
        :disabled="pending"
        @click="resend"
      >
        Send the email again
      </Button>
      <ResendStatus :state="state" />
    </div>
  </div>
</template>
