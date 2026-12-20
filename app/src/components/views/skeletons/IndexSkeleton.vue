<script setup lang="ts">
/** Placeholder of Index while its first read runs: two figure panels over a wide chart and a side column. */
import { Skeleton } from "@/components/ui/skeleton";
</script>

<template>
  <div class="flex flex-col" aria-busy="true" data-testid="view-skeleton">
    <span class="sr-only">Loading…</span>
    <div class="grid gap-px border-b border-border lg:grid-cols-2">
      <Skeleton class="h-28 rounded-none" />
      <Skeleton class="h-28 rounded-none" />
    </div>
    <div class="grid gap-px lg:grid-cols-4">
      <Skeleton class="h-56 rounded-none lg:col-span-3" />
      <Skeleton class="h-56 rounded-none" />
    </div>
  </div>
</template>
