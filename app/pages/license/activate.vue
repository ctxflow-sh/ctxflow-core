<script setup lang="ts">
/**
 * Target of the email link `/license/activate#token=…`. The plugin `license-token.client` has moved
 * the token out of the address into browser storage; this page takes it once and activates.
 */
import LicenseActivate from "@/components/app/LicenseActivate.vue";
import {
  activationFailure,
  takeActivationToken,
  type ActivationState,
} from "@/lib/license-view";
import type { LicenseStatus } from "#shared/license";

useHead({ title: "Activate license · ctxflow" });

const state = ref<ActivationState>("loading");
const plan = ref<string | null>(null);

/** A reload after success has no token: the page shows success when the instance is active. */
async function showCurrentStatus(): Promise<void> {
  try {
    const current = await $fetch<LicenseStatus>("/api/license");
    plan.value = current.plan;
    state.value = current.state === "active" ? "success" : "invalid";
  } catch {
    state.value = "invalid";
  }
}

onMounted(async () => {
  const token = takeActivationToken();
  if (token === null || token.trim() === "") {
    await showCurrentStatus();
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
