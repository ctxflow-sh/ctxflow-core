<script setup lang="ts">
import "vue-sonner/style.css";
import { computed, onErrorCaptured, ref, watch } from "vue";
import { RouterView, useRoute } from "vue-router";
import ErrorPage from "@/components/app/ErrorPage.vue";
import { Toaster } from "@/components/ui/sonner";
import { TooltipProvider } from "@/components/ui/tooltip";
import AuthLayout from "@/layouts/AuthLayout.vue";
import DefaultLayout from "@/layouts/DefaultLayout.vue";

const route = useRoute();
// A page of another route or of other route params (another project, environment, run) is a new
// page; the query string and the `tab` param are page state and keep the same one (and its focus).
const pageKey = computed(() => {
  const params = { ...route.params, tab: undefined };
  return `${String(route.name ?? route.matched.at(-1)?.path)}:${JSON.stringify(params)}`;
});
const layout = computed(() =>
  route.meta.layout === "auth" ? AuthLayout : DefaultLayout,
);

// A page that throws while it renders shows the error page instead of a blank screen.
const failure = ref<Error | null>(null);
onErrorCaptured((error) => {
  failure.value = error instanceof Error ? error : new Error(String(error));
  return false;
});
watch(
  () => route.fullPath,
  () => (failure.value = null),
);
</script>

<template>
  <TooltipProvider>
    <component :is="layout">
      <ErrorPage
        v-if="failure"
        inline
        :status-code="500"
        @retry="failure = null"
      />
      <RouterView v-else :key="pageKey" />
    </component>
    <Toaster />
  </TooltipProvider>
</template>
