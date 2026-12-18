<script setup lang="ts">
/** First-visit route: creates the first administrator of an empty instance, then continues as a sign-in does. */
import { useQuery } from "@tanstack/vue-query";
import { useTitle } from "@vueuse/core";
import { computed, ref } from "vue";
import QueryState from "@/components/app/QueryState.vue";
import SetupForm from "@/components/auth/SetupForm.vue";
import { useTerms } from "@/composables/useTerms";
import { errorCode } from "@/lib/errors";
import { authProvidersQueryOptions, queryClient } from "@/lib/query-client";
import { createFirstAdmin } from "@/generated/api/sdk.gen";

useTitle("Set up · ctxflow");

const {
  data: providers,
  isPending: providersPending,
  error: providersError,
  isFetching: providersFetching,
  refetch,
} = useQuery(authProvidersQueryOptions());
const {
  pending: legalPending,
  failed: legalFailed,
  termsUrl,
  privacyUrl,
  accepted,
  remember: rememberTerms,
} = useTerms();

const pending = ref(false);
const failure = ref<string | undefined>(undefined);
const error = computed(() =>
  legalFailed.value ? "load_failed" : failure.value,
);

/** Creates the account (the response signs the user in) and opens `/`, where the guard sends a user without an organization to onboarding. */
async function onSubmit(
  name: string,
  email: string,
  password: string,
): Promise<void> {
  rememberTerms();
  pending.value = true;
  failure.value = undefined;
  try {
    (
      await createFirstAdmin({
        body: { name, email, password },
        throwOnError: true,
      })
    ).data;
    location.assign("/");
    return;
  } catch (cause) {
    const code = errorCode(cause);
    failure.value =
      code === "not_instance_admin" || code === "already_set_up"
        ? code
        : "failed";
    // The guard sends a set-up instance away from /setup; drop its cached "not set up" answer.
    if (code === "already_set_up") {
      await queryClient.invalidateQueries({
        queryKey: authProvidersQueryOptions().queryKey,
      });
    }
  }
  pending.value = false;
}
</script>

<template>
  <QueryState
    :pending="legalPending || providersPending"
    :error="providersError"
    @retry="refetch()"
  >
    <template #loading><span class="sr-only">Loading…</span></template>
    <SetupForm
      v-model:accepted="accepted"
      :admin-configured="providers?.setupAdminConfigured ?? false"
      :error="error"
      :pending="pending || providersFetching || legalFailed"
      :terms-url="termsUrl"
      :privacy-url="privacyUrl"
      @submit="onSubmit"
      @retry="refetch()"
    />
  </QueryState>
</template>
