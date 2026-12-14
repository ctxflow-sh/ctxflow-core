<script setup lang="ts">
import "vue-sonner/style.css";
import { computed, onErrorCaptured, onMounted, ref, watch } from "vue";
import { RouterView, useRoute } from "vue-router";
import { toast } from "vue-sonner";
import ErrorPage from "@/components/app/ErrorPage.vue";
import SettingsSkeleton from "@/components/app/SettingsSkeleton.vue";
import { Toaster } from "@/components/ui/sonner";
import { TooltipProvider } from "@/components/ui/tooltip";
import AuthLayout from "@/layouts/AuthLayout.vue";
import DefaultLayout from "@/layouts/DefaultLayout.vue";
import { errorMessage, errorStatus } from "@/lib/errors";
import { takeFlash } from "@/lib/flash";

const route = useRoute();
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

onMounted(() => {
  const message = takeFlash();
  if (message !== null) toast.success(message);
});
</script>

<template>
  <TooltipProvider>
    <component :is="layout">
      <ErrorPage
        v-if="failure"
        inline
        :status-code="errorStatus(failure) ?? 500"
        :message="errorMessage(failure, 'The page could not be loaded.')"
        @retry="failure = null"
      />
      <!-- A page may await its data in its setup: it shows once ready, and the one it leaves stays until then. The key remounts it when the path changes. -->
      <RouterView v-else v-slot="{ Component, route: current }">
        <Suspense>
          <component :is="Component" :key="current.path" />
          <template #fallback><SettingsSkeleton /></template>
        </Suspense>
      </RouterView>
    </component>
    <Toaster />
  </TooltipProvider>
</template>
