<script setup lang="ts">
/** Target of the email link `/license/activate#token=…`: reads the token, activates, clears the hash. */
import LicenseActivate from "@/components/app/LicenseActivate.vue";
import { activationFailure, type ActivationState } from "@/lib/license-view";
import type { LicenseStatus } from "#shared/license";

useHead({ title: "Activate license · ctxflow" });

const state = ref<ActivationState>("loading");
const plan = ref<string | null>(null);

onMounted(async () => {
  const token = new URLSearchParams(window.location.hash.slice(1)).get("token");
  // The token never stays in the address bar or the history.
  history.replaceState(history.state, "", window.location.pathname);
  if (token === null || token.trim() === "") {
    state.value = "invalid";
    return;
  }
  try {
    const result = await $fetch<LicenseStatus>("/api/license/activate", {
      method: "POST",
      body: { activation_token: token },
    });
    plan.value = result.plan;
    state.value = "success";
    await refreshNuxtData(["license-status", "entitlements"]);
  } catch (e) {
    state.value = activationFailure(e);
  }
});
</script>

<template>
  <div class="flex justify-center pt-8" data-testid="license-activate-page">
    <LicenseActivate
      :state="state"
      :plan="plan"
      @action="navigateTo('/license')"
    />
  </div>
</template>
