<script setup lang="ts">
/** Placeholder of Usage while its first reads run: a strip of two tiles, two panels and the quality column. */
import { Skeleton } from "@/components/ui/skeleton";
</script>

<template>
  <div class="flex flex-col" aria-busy="true" data-testid="view-skeleton">
    <span class="sr-only">Loading…</span>
    <div class="grid lg:grid-cols-3">
      <div class="lg:col-span-2">
        <div class="grid border-b border-border sm:grid-cols-2">
          <Skeleton class="h-24 rounded-none" />
          <Skeleton class="h-24 rounded-none" />
        </div>
        <div class="grid gap-px md:grid-cols-2">
          <Skeleton class="h-44 rounded-none" />
          <Skeleton class="h-44 rounded-none" />
        </div>
      </div>
      <Skeleton class="h-72 rounded-none" />
    </div>
  </div>
</template>
