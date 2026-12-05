<script setup lang="ts">
/** The signed-in account: delete it (confirmed by email), confirmed by a link sent to the user's email. */
import { toast } from "vue-sonner";
import AccountSettings from "@/components/app/AccountSettings.vue";
import { errorMessage } from "@/lib/errors";
import { accountDeleteImpactSchema } from "#shared/purge";

useHead({ title: "Account · ctxflow" });

const session = useSession();
const now = useClientNow();
const email = computed(() => session.value?.user.email ?? "");

const { data, refresh } = useFetch("/api/account/delete-impact", {
  key: "account-delete-impact",
  server: false,
  transform: (raw) => accountDeleteImpactSchema.parse(raw),
});
const confirmOpen = ref(false);
watch(confirmOpen, (isOpen) => {
  if (isOpen) void refresh();
});

const deleting = ref(false);
/** Asks for the confirmation email; the account goes when the user opens its link. */
async function requestDelete(): Promise<void> {
  deleting.value = true;
  const { error } = await useAuthClient().deleteUser({ callbackURL: "/login" });
  deleting.value = false;
  if (error) {
    toast.error(errorMessage(error, "Could not start the account deletion."));
    void refresh();
    return;
  }
  confirmOpen.value = false;
  toast.success(`We sent a confirmation link to ${email.value}.`);
}
</script>

<template>
  <AccountSettings
    v-if="data && now !== null"
    v-model:open="confirmOpen"
    :email="email"
    :impact="data.impact"
    :now="now"
    :blocked-by="data.blockedBy"
    :deleting="deleting"
    @delete="requestDelete"
  />
</template>
