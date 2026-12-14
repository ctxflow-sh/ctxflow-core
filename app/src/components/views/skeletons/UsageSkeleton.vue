<script setup lang="ts">
/** Placeholder of Usage while its first reads run: two cards, a wide card and a side column of two. */
import { Skeleton } from "@/components/ui/skeleton";
</script>

<template>
  <div
    class="flex flex-col gap-4 sm:gap-5"
    aria-busy="true"
    data-testid="view-skeleton"
  >
    <span class="sr-only">Loading…</span>
    <div class="grid gap-4 sm:grid-cols-2">
      <Skeleton class="h-40 rounded-lg" />
      <Skeleton class="h-40 rounded-lg" />
    </div>
    <div class="grid gap-4 lg:grid-cols-3">
      <Skeleton class="h-64 rounded-lg lg:col-span-2" />
      <div class="flex flex-col gap-4">
        <Skeleton class="h-30 rounded-lg" />
        <Skeleton class="h-30 rounded-lg" />
      </div>
    </div>
  </div>
</template>
