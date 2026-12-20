<script setup lang="ts">
/** Placeholder of Health while its first read runs: the two strips and three columns of panels. */
import { Skeleton } from "@/components/ui/skeleton";
</script>

<template>
  <div class="flex flex-col" aria-busy="true" data-testid="view-skeleton">
    <span class="sr-only">Loading…</span>
    <div class="grid grid-cols-2 border-b border-border lg:grid-cols-4">
      <Skeleton v-for="n in 4" :key="n" class="h-24 rounded-none" />
    </div>
    <div class="grid grid-cols-2 border-b border-border sm:grid-cols-5">
      <Skeleton v-for="n in 5" :key="n" class="h-14 rounded-none" />
    </div>
    <div class="grid gap-px md:grid-cols-2 lg:grid-cols-3">
      <Skeleton v-for="n in 3" :key="n" class="h-64 rounded-none" />
    </div>
  </div>
</template>
