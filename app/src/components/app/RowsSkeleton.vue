<script setup lang="ts">
/** The loading state of a settings list: one bar per expected row. */
import { Skeleton } from "@/components/ui/skeleton";

defineProps<{
  rows: number;
  /** The height class of each bar. */
  height: "h-8" | "h-12";
}>();
</script>

<template>
  <div class="flex flex-col gap-2 px-3.5 py-3" aria-busy="true">
    <span class="sr-only">Loading…</span>
    <Skeleton v-for="n in rows" :key="n" :class="`${height} w-full`" />
  </div>
</template>
