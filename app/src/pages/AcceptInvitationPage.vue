<script setup lang="ts">
/** Accept or decline an invitation. Requires a session (the guard handles it). */
import { useQuery } from "@tanstack/vue-query";
import { useTitle } from "@vueuse/core";
import { useRoute, useRouter } from "vue-router";
import CtxflowLockup from "@/components/brand/CtxflowLockup.vue";
import { Button } from "@/components/ui/button";
import { useAnswerInvitation } from "@/composables/useAnswerInvitation";
import { useAuthClient } from "@/composables/useAuthClient";

useTitle("Invitation · ctxflow");

const router = useRouter();
const invitationId = String(useRoute().params.id);

const { data: invitation, isSuccess } = useQuery({
  queryKey: ["invitation", invitationId],
  queryFn: async () => {
    const { data } = await useAuthClient().organization.getInvitation({
      query: { id: invitationId },
    });
    return data;
  },
});

const { busy, answer } = useAnswerInvitation();

async function respond(accept: boolean): Promise<void> {
  const name = invitation.value?.organizationName ?? "the organization";
  if ((await answer(invitationId, accept, name)) === "declined") {
    await router.push("/");
  }
}
</script>

<template>
  <div
    data-testid="invitation-card"
    class="w-full max-w-sm rounded-xl border border-border bg-card p-8 shadow-[0_18px_48px_rgba(0,0,0,.55)]"
  >
    <div class="mb-8 flex flex-col items-center gap-4">
      <CtxflowLockup :size="22" />
    </div>
    <h1 class="sr-only">Invitation</h1>
    <p
      v-if="isSuccess && !invitation"
      role="alert"
      data-testid="invitation-missing"
      class="text-center text-sm text-muted-foreground"
    >
      This invitation is invalid, expired or was sent to another email.
    </p>
    <template v-else-if="invitation">
      <p class="mb-6 text-center text-sm text-muted-foreground">
        <span class="text-foreground">{{ invitation.inviterEmail }}</span>
        invited you to
        <span class="text-foreground">{{ invitation.organizationName }}</span>
        as <span class="font-mono">{{ invitation.role }}</span>.
      </p>
      <div class="flex gap-3">
        <Button
          class="flex-1"
          data-testid="invitation-accept"
          :disabled="busy !== null"
          @click="respond(true)"
          >Accept</Button
        >
        <Button
          variant="outline"
          class="flex-1"
          data-testid="invitation-decline"
          :disabled="busy !== null"
          @click="respond(false)"
          >Decline</Button
        >
      </div>
    </template>
  </div>
</template>
