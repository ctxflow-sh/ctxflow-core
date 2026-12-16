<script setup lang="ts">
/** Placeholder of a settings page (a section header and two rows) while its data or the client clock is not there yet. */
import { Skeleton } from "@/components/ui/skeleton";
</script>

<template>
  <div
    class="flex min-h-0 flex-1 flex-col"
    data-page-edge
    data-testid="settings-loading"
    aria-busy="true"
  >
    <span class="sr-only">Loading…</span>
    <Skeleton class="h-8 w-full rounded-none" />
    <div
      v-for="n in 2"
      :key="n"
      class="flex flex-col gap-2 border-b border-border px-3.5 py-3"
    >
      <Skeleton class="h-4 w-48" />
      <Skeleton class="h-3 w-80 max-w-full" />
    </div>
  </div>
</template>
