<script setup lang="ts">
/** Placeholder of a list or table (rows of one line each) while its first read runs. */
import { withDefaults } from "vue";
import { Skeleton } from "@/components/ui/skeleton";

withDefaults(defineProps<{ rows?: number }>(), { rows: 6 });
</script>

<template>
  <div class="flex flex-col gap-2" aria-busy="true" data-testid="view-skeleton">
    <span class="sr-only">Loading…</span>
    <Skeleton v-for="n in rows" :key="n" class="h-12 w-full rounded-lg" />
  </div>
</template>
