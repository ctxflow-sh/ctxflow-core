<script setup lang="ts">
/** Page for a failed route or a failed load: a 404 says so; any other failure offers to try again. */
import { computed } from "vue";
import { RouterLink } from "vue-router";
import { Button } from "@/components/ui/button";

const props = defineProps<{
  statusCode: number;
  /** What the server or the client said; a default text stands in when it is absent. */
  message?: string;
  /** Inside a layout (a page that failed to load): no full-height box. */
  inline?: boolean;
}>();
defineEmits<{ retry: [] }>();

const notFound = computed(() => props.statusCode === 404);
</script>

<template>
  <component
    :is="inline ? 'section' : 'main'"
    :class="[
      'mx-auto flex max-w-md flex-col items-center justify-center gap-4 p-8 text-center',
      inline ? 'px-12 py-20 sm:px-14' : 'min-h-screen',
    ]"
    data-testid="error-page"
  >
    <p class="font-mono text-xs tracking-widest text-muted-foreground">
      {{ statusCode }}
    </p>
    <h1 class="text-xl font-semibold">
      {{ notFound ? "Not found" : "Something went wrong" }}
    </h1>
    <p class="text-sm text-muted-foreground">
      {{
        message ??
        (notFound
          ? "This page does not exist."
          : "The page could not be loaded.")
      }}
    </p>
    <div class="flex gap-2">
      <Button v-if="!notFound" data-testid="error-retry" @click="$emit('retry')"
        >Try again</Button
      >
      <Button as-child variant="outline" data-testid="error-home">
        <RouterLink to="/projects">Projects</RouterLink>
      </Button>
    </div>
  </component>
</template>
