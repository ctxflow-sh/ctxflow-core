<script setup lang="ts">
/**
 * Before the first organization: the server refuses to create one while the email is not confirmed, on an instance
 * that can send mail. Says so from the start and mails the link again. While it shows, coming back to the window
 * reads the session again, so it goes away once the email is confirmed elsewhere (or leads to /login when the session
 * ended). `dismissed`: it is going away with the focus inside, and the page says where the focus goes.
 */
import { useQuery } from "@tanstack/vue-query";
import { useEventListener } from "@vueuse/core";
import { computed, useTemplateRef, watch } from "vue";
import { useRouter } from "vue-router";
import ResendStatus from "@/components/app/ResendStatus.vue";
import { Button } from "@/components/ui/button";
import { useResendVerification } from "@/composables/useResendVerification";
import { loadSession, useSession } from "@/composables/useSession";
import { authProvidersQueryOptions } from "@/lib/query-client";

const emit = defineEmits<{ dismissed: [] }>();

const router = useRouter();
const session = useSession();
const { data: providers } = useQuery(authProvidersQueryOptions());
const applies = computed(
  () =>
    session.value?.user.emailVerified === false &&
    providers.value?.mail === true,
);
const { pending, state, resend } = useResendVerification();
useEventListener("focus", async () => {
  if (applies.value && (await loadSession()) === null) {
    await router.push("/login");
  }
});

// Runs before the notice leaves the DOM, while the focused element is still in it.
const box = useTemplateRef<HTMLDivElement>("box");
watch(applies, (now) => {
  if (!now && box.value?.contains(document.activeElement)) emit("dismissed");
});
</script>

<template>
  <div
    v-if="applies"
    ref="box"
    class="flex flex-col items-start gap-2 rounded-lg border border-primary/40 px-4 py-3 text-sm"
    data-testid="confirm-email-notice"
  >
    <p class="w-full wrap-anywhere">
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
