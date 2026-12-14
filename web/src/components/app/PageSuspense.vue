<script setup lang="ts">
/**
 * Boundary of a page whose setup waits for its context (`await useEnvironmentView()`): while it
 * waits, a skeleton; when it throws (a 404 for an environment that is not the caller's, or a failed
 * load), the error page with Try again, which sets the page up again.
 */
import { computed, onErrorCaptured, ref } from "vue";
import ErrorPage from "@/components/app/ErrorPage.vue";
import SettingsSkeleton from "@/components/app/SettingsSkeleton.vue";
import { errorMessage, errorStatus, isNotFound } from "@/lib/errors";

const failure = ref<unknown>(null);
/** Changes on every retry, so the page is set up from scratch. */
const attempt = ref(0);
onErrorCaptured((error) => {
  failure.value = error;
  return false;
});
const statusCode = computed(() =>
  isNotFound(failure.value) ? 404 : (errorStatus(failure.value) ?? 500),
);
function retry(): void {
  failure.value = null;
  attempt.value += 1;
}
</script>

<template>
  <ErrorPage
    v-if="failure !== null"
    inline
    :status-code="statusCode"
    :message="errorMessage(failure, 'The page could not be loaded.')"
    @retry="retry"
  />
  <Suspense v-else :key="attempt">
    <slot />
    <template #fallback><SettingsSkeleton /></template>
  </Suspense>
</template>
