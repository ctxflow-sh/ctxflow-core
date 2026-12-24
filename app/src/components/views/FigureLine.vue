<script setup lang="ts">
/** The figure over a chart and, after it, what it counts. */
defineProps<{ value: string }>();
</script>

<template>
  <p class="truncate text-xs text-muted-foreground">
    <strong class="mr-1.5 text-lg font-semibold text-foreground">{{
      value
    }}</strong><slot />
  </p>
</template>
