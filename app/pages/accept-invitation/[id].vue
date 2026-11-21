<script setup lang="ts">
/** Accept or decline an invitation. Requires a session (the guard handles it). */
import { toast } from "vue-sonner";
import CtxflowLockup from "@/components/brand/CtxflowLockup.vue";
import { Button } from "@/components/ui/button";
import { errorMessage } from "@/lib/errors";

definePageMeta({ layout: "auth" });
useHead({ title: "Invitation · ctxflow" });

const invitationId = String(useRoute().params.id);

const { data: invitation, status } = useAsyncData(
  `invitation-${invitationId}`,
  async () => {
    const { data } = await useAuthClient().organization.getInvitation({
      query: { id: invitationId },
    });
    return data;
  },
  { server: false },
);

const pending = ref(false);

async function answer(accept: boolean): Promise<void> {
  pending.value = true;
  const client = useAuthClient().organization;
  const { error } = accept
    ? await client.acceptInvitation({ invitationId })
    : await client.rejectInvitation({ invitationId });
  if (error) {
    pending.value = false;
    toast.error(errorMessage(error, "Could not answer the invitation."));
    return;
  }
  await loadSession();
  await navigateTo(accept ? "/projects" : "/");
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
    <p
      v-if="status === 'success' && !invitation"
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
          :disabled="pending"
          @click="answer(true)"
          >Accept</Button
        >
        <Button
          variant="outline"
          class="flex-1"
          data-testid="invitation-decline"
          :disabled="pending"
          @click="answer(false)"
          >Decline</Button
        >
      </div>
    </template>
  </div>
</template>
