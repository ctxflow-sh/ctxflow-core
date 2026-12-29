<script setup lang="ts">
/** What is on screen could not be read again: says so, with a retry. */
import { Button } from "@/components/ui/button";

defineProps<{
  /** What is old, e.g. "This run". */
  what: string;
}>();
defineEmits<{ retry: [] }>();
</script>

<template>
  <div
    role="alert"
    class="flex flex-wrap items-center gap-3 border-b border-destructive/50 px-4 py-2 text-sm"
    data-testid="judge-run-stale"
  >
    <p class="text-destructive">
      {{ what }} is not up to date: ctxflow could not be reached.
    </p>
    <Button variant="outline" size="sm" @click="$emit('retry')"
      >Try again</Button
    >
  </div>
</template>
