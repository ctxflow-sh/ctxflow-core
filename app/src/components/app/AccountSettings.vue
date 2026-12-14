<script setup lang="ts">
/**
 * Account settings: who is signed in and "delete my account". With the account delete blocked the button is off
 * and the zone says which organization to hand over or delete. Presentational.
 */
import DangerZone from "@/components/app/DangerZone.vue";
import type { BlockedOrganization, DeleteImpact } from "@/lib/account-data";

defineProps<{
  email: string;
  impact: DeleteImpact;
  now: number;
  /** Organizations where the user is the only owner and others are members. */
  blockedBy?: BlockedOrganization[];
  /** Id of the active organization, to link to its Members page. */
  activeOrganizationId?: string | null;
  deleting?: boolean;
}>();
defineEmits<{ delete: [] }>();
/** Open state of the delete confirmation, so the page can load the impact when it opens. */
const confirmOpen = defineModel<boolean>("open", { default: false });
</script>

<template>
  <section
    class="mx-auto flex max-w-3xl flex-col gap-6"
    data-testid="account-settings"
  >
    <div>
      <h1 class="text-2xl font-semibold tracking-[-0.02em]">Account</h1>
      <p class="text-sm text-muted-foreground">
        Signed in as
        <span class="font-mono text-[13px] text-foreground">{{ email }}</span>.
      </p>
    </div>

    <DangerZone
      v-model:open="confirmOpen"
      scope="account"
      :name="email"
      :impact="impact"
      :now="now"
      :blocked-by="blockedBy"
      :active-organization-id="activeOrganizationId"
      :deleting="deleting"
      @delete="$emit('delete')"
    />
  </section>
</template>
