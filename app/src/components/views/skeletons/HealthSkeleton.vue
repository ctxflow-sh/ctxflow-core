<script setup lang="ts">
/** Placeholder of Health while its first read runs: four tiles, the secondary strip and the attention list. */
import { Skeleton } from "@/components/ui/skeleton";
</script>

<template>
  <div
    class="flex flex-col gap-4 sm:gap-5"
    aria-busy="true"
    data-testid="view-skeleton"
  >
    <span class="sr-only">Loading…</span>
    <div class="grid grid-cols-2 gap-3 lg:grid-cols-4 lg:gap-4">
      <Skeleton v-for="n in 4" :key="n" class="h-36 rounded-lg" />
    </div>
    <div
      class="grid grid-cols-2 gap-px overflow-hidden rounded-lg border border-border sm:grid-cols-5"
    >
      <Skeleton v-for="n in 5" :key="n" class="h-16 rounded-none" />
    </div>
    <Skeleton class="h-32 rounded-lg" />
  </div>
</template>
