<script setup lang="ts">
/**
 * Account settings: who is signed in, the unconfirmed email, the password (when the account has one) and "delete my account". With the account delete blocked the button is off
 * and the zone says which organization to hand over or delete. Presentational.
 */
import DangerZone from "@/components/app/DangerZone.vue";
import EdgePage from "@/components/app/EdgePage.vue";
import EmailVerificationSection from "@/components/app/EmailVerificationSection.vue";
import PageNote from "@/components/app/PageNote.vue";
import PasswordSection from "@/components/app/PasswordSection.vue";
import type { BlockedOrganization, DeleteImpact } from "@/lib/account-data";
import ViewHeader from "@/components/views/ViewHeader.vue";

defineProps<{
  email: string;
  /** The email is not confirmed yet: offer to mail the link again. */
  emailUnverified?: boolean;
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
  <EdgePage data-testid="account-settings">
    <ViewHeader title="Account" />
    <PageNote>
      Signed in as
      <span class="font-mono text-[13px] text-foreground">{{ email }}</span>.
    </PageNote>

    <EmailVerificationSection v-if="emailUnverified" />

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
  </EdgePage>
</template>
