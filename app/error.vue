<script setup lang="ts">
/** Page for a failed route: a 404 says so; any other failure offers to try again. */
import type { NuxtError } from "#app";
import { Button } from "@/components/ui/button";

const props = defineProps<{ error: NuxtError }>();
const notFound = computed(() => props.error.statusCode === 404);
const route = useRoute();

/** Clears the error and loads the page again. */
async function retry(): Promise<void> {
  await clearError({ redirect: route.fullPath });
}
async function home(): Promise<void> {
  await clearError({ redirect: "/projects" });
}
</script>

<template>
  <main
    class="mx-auto flex min-h-screen max-w-md flex-col items-center justify-center gap-4 p-8 text-center"
    data-testid="error-page"
  >
    <p class="font-mono text-xs tracking-widest text-muted-foreground">
      {{ error.statusCode }}
    </p>
    <h1 class="text-xl font-semibold">
      {{ notFound ? "Not found" : "Something went wrong" }}
    </h1>
    <p class="text-sm text-muted-foreground">
      {{
        notFound
          ? (error.statusMessage ?? "This page does not exist.")
          : (error.statusMessage ?? "The page could not be loaded.")
      }}
    </p>
    <div class="flex gap-2">
      <Button v-if="!notFound" data-testid="error-retry" @click="retry"
        >Try again</Button
      >
      <Button variant="outline" data-testid="error-home" @click="home"
        >Projects</Button
      >
    </div>
  </main>
</template>
