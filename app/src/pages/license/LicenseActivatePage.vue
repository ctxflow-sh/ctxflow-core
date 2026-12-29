<script setup lang="ts">
/**
 * Target of the email link `/license/activate#token=…`. `stashActivationTokenFromAddress` has moved
 * the token out of the address into browser storage; this page takes it once and asks the admin to
 * confirm. It never activates on its own: a link can come from anyone, and an activation can replace
 * the license the instance holds. The token only travels in the body of the activation request.
 */
import { useMutation, useQueryClient } from "@tanstack/vue-query";
import { useTitle } from "@vueuse/core";
import { onMounted, ref } from "vue";
import { useRouter } from "vue-router";
import EdgePage from "@/components/app/EdgePage.vue";
import ViewHeader from "@/components/views/ViewHeader.vue";
import LicenseActivate from "@/components/app/LicenseActivate.vue";
import {
  activationFailure,
  takeActivationToken,
  type ActivationState,
  type CurrentLicense,
} from "@/lib/license-view";
import { operationKey } from "@/lib/api-client";
import { errorReason } from "@/lib/errors";
import {
  activateLicenseMutation,
  getLicenseStatusOptions,
} from "@/generated/api/@tanstack/vue-query.gen";

useTitle("Activate license · ctxflow");

const router = useRouter();
const queryClient = useQueryClient();
const activateMutation = useMutation(activateLicenseMutation());

const state = ref<ActivationState>("loading");
const plan = ref<string | null>(null);
const current = ref<CurrentLicense | null>(null);
const accountUrl = ref<string | null>(null);
/** The token waiting for the admin's confirmation (kept in memory only). */
const pendingToken = ref<string | null>(null);

/**
 * No token to confirm (a reload, a link without its fragment, or one already used): nothing was
 * activated here, so the page says so and shows the license the instance holds.
 */
async function showNoToken(): Promise<void> {
  try {
    const status = await queryClient.query(getLicenseStatusOptions());
    current.value = { state: status.state, plan: status.plan, exp: status.exp };
    accountUrl.value = status.canManage ? status.accountUrl : null;
  } catch {
    current.value = null;
  }
  state.value = "no-token";
}

onMounted(async () => {
  const token = takeActivationToken();
  if (token === null || token.trim() === "") {
    await showNoToken();
    return;
  }
  try {
    const status = await queryClient.query(getLicenseStatusOptions());
    if (!status.canManage) {
      state.value = "forbidden";
      return;
    }
    accountUrl.value = status.accountUrl;
    askToConfirm(token, status);
  } catch (e) {
    state.value = activationFailure(e);
  }
});

/** Shows the confirmation with the license that the activation would replace. */
function askToConfirm(token: string, status: CurrentLicense): void {
  current.value = { state: status.state, plan: status.plan, exp: status.exp };
  pendingToken.value = token;
  state.value = "confirm";
}

/** Runs the activation, only after the admin clicked Activate. */
async function confirm(): Promise<void> {
  const token = pendingToken.value;
  if (token === null) return;
  pendingToken.value = null;
  state.value = "loading";
  try {
    const result = await activateMutation.mutateAsync({
      body: {
        activation_token: token,
        replace: current.value !== null && current.value.state !== "unlicensed",
      },
    });
    plan.value = result.plan;
    state.value = "success";
    await Promise.all([
      queryClient.invalidateQueries({
        queryKey: operationKey("getLicenseStatus"),
      }),
      queryClient.invalidateQueries({
        queryKey: operationKey("getEntitlements"),
      }),
      // The usage notices depend on the plan.
      queryClient.invalidateQueries({ queryKey: operationKey("getUsage") }),
    ]);
  } catch (e) {
    if (errorReason(e) === "replace_required") {
      // The instance got a license since the page loaded: show it and ask again, never auto-confirm.
      try {
        const status = await queryClient.query({
          ...getLicenseStatusOptions(),
          staleTime: 0,
        });
        askToConfirm(token, status);
        return;
      } catch (reload) {
        state.value = activationFailure(reload);
        return;
      }
    }
    state.value = activationFailure(e);
  }
}

/** Drops the token and leaves without activating. */
function cancel(): void {
  pendingToken.value = null;
  void router.push("/license");
}
</script>

<template>
  <EdgePage data-testid="license-activate-page">
    <ViewHeader title="Activate license" />
    <div class="flex justify-center px-4 pt-8">
      <LicenseActivate
        :state="state"
        :plan="plan"
        :current="current"
        :account-url="accountUrl"
        @action="router.push('/license')"
        @confirm="confirm"
        @cancel="cancel"
      />
    </div>
  </EdgePage>
</template>
