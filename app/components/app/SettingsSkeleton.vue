<script setup lang="ts">
/** Placeholder of a settings page (title and two sections) while its data or the client clock is not there yet. */
import { Skeleton } from "@/components/ui/skeleton";
</script>

<template>
  <section
    class="mx-auto flex max-w-3xl flex-col gap-6"
    data-testid="settings-loading"
    aria-busy="true"
  >
    <span class="sr-only">Loading…</span>
    <div class="flex flex-col gap-2">
      <Skeleton class="h-7 w-40" />
      <Skeleton class="h-4 w-72" />
    </div>
    <Skeleton class="h-16 w-full rounded-xl" />
    <Skeleton class="h-40 w-full rounded-xl" />
  </section>
</template>
