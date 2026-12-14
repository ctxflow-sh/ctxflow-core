<script setup lang="ts">
/** The one alert of a screen: a single line in a state colour, an optional (i) and one action. */

import { RouterLink } from "vue-router";
import { CircleX, TriangleAlert } from "@lucide/vue";
import type { RouteLocationRaw } from "vue-router";

defineProps<{
  tone: "attention" | "failed";
  action?: { label: string; to: RouteLocationRaw };
}>();
</script>

<template>
  <p
    role="alert"
    :class="[
      'flex flex-wrap items-center gap-x-2 gap-y-1 rounded-md border px-3 py-2 text-sm',
      tone === 'failed'
        ? 'border-destructive/60 bg-destructive/5 text-destructive'
        : 'border-warning/60 bg-warning/5 text-warning',
    ]"
    data-testid="alert-line"
    :data-tone="tone"
  >
    <component
      :is="tone === 'failed' ? CircleX : TriangleAlert"
      class="size-4 shrink-0"
      aria-hidden="true"
    />
    <span class="min-w-0 flex-1 basis-48"><slot /></span>
    <RouterLink
      v-if="action"
      :to="action.to"
      class="font-medium text-primary underline-offset-2 hover:underline sm:ml-auto"
      data-testid="alert-action"
      >{{ action.label }} →</RouterLink
    >
  </p>
</template>
