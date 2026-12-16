<script setup lang="ts">
/**
 * Account settings: who is signed in, the password (when the account has one) and "delete my account". With the account delete blocked the button is off
 * and the zone says which organization to hand over or delete. Presentational.
 */
import DangerZone from "@/components/app/DangerZone.vue";
import PasswordSection from "@/components/app/PasswordSection.vue";
import type { BlockedOrganization, DeleteImpact } from "@/lib/account-data";
import ViewHeader from "@/components/views/ViewHeader.vue";

defineProps<{
  email: string;
  impact: DeleteImpact;
  now: number;
  /** Organizations where the user is the only owner and others are members. */
  blockedBy?: BlockedOrganization[];
  /** Id of the active organization, to link to its Members page. */
  activeOrganizationId?: string | null;
  deleting?: boolean;
  /** Show the password card: password sign-in is on and the account has a password. */
  canChangePassword?: boolean;
  changingPassword?: boolean;
  passwordError?: string;
  /** Changes after each successful change: the card is rebuilt with empty fields. */
  passwordVersion?: number;
}>();
defineEmits<{
  delete: [];
  changePassword: [current: string, next: string];
}>();
/** Open state of the delete confirmation, so the page can load the impact when it opens. */
const confirmOpen = defineModel<boolean>("open", { default: false });
</script>

<template>
  <section
    class="mx-auto flex max-w-3xl flex-col gap-6"
    data-testid="account-settings"
  >
    <div>
      <ViewHeader title="Account" />
      <p class="text-sm text-muted-foreground">
        Signed in as
        <span class="font-mono text-[13px] text-foreground">{{ email }}</span>.
      </p>
    </div>

    <PasswordSection
      v-if="canChangePassword"
      :key="passwordVersion"
      :changing="changingPassword"
      :error="passwordError"
      @change="(current, next) => $emit('changePassword', current, next)"
    />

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
