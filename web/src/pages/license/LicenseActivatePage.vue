<script setup lang="ts">
/**
 * Target of the email link `/license/activate#token=…`. `stashActivationTokenFromAddress` has moved
 * the token out of the address into browser storage; this page takes it once and activates. The
 * token only travels in the body of the activation request.
 */
import { useMutation, useQueryClient } from "@tanstack/vue-query";
import { useTitle } from "@vueuse/core";
import { onMounted, ref } from "vue";
import { useRouter } from "vue-router";
import LicenseActivate from "@/components/app/LicenseActivate.vue";
import {
  activationFailure,
  takeActivationToken,
  type ActivationState,
} from "@/lib/license-view";
import { orpc } from "@/lib/orpc";

useTitle("Activate license · ctxflow");

const router = useRouter();
const queryClient = useQueryClient();
const activateMutation = useMutation(
  orpc.license.activate.create.mutationOptions(),
);

const state = ref<ActivationState>("loading");
const plan = ref<string | null>(null);

/** A reload after success has no token: the page shows success when the instance is active. */
async function showCurrentStatus(): Promise<void> {
  try {
    const current = await queryClient.fetchQuery(
      orpc.license.status.get.queryOptions(),
    );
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
    const result = await activateMutation.mutateAsync({
      activation_token: token,
    });
    plan.value = result.plan;
    state.value = "success";
    await Promise.all([
      queryClient.invalidateQueries({ queryKey: orpc.license.status.key() }),
      queryClient.invalidateQueries({
        queryKey: orpc.instance.entitlements.key(),
      }),
    ]);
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
      @action="router.push('/license')"
    />
  </div>
</template>
