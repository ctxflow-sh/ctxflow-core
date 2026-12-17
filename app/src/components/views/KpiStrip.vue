<script setup lang="ts">
/**
 * A grid of {@link KpiTile}s separated by 1 px lines, edge to edge. One column on a phone, two from
 * `sm`, `cols` from `lg`.
 */
const COLS = {
  1: "sm:grid-cols-1! lg:grid-cols-1!",
  2: "lg:grid-cols-2",
  3: "lg:grid-cols-3",
  4: "lg:grid-cols-4",
  5: "lg:grid-cols-5",
  6: "lg:grid-cols-6",
} as const;

withDefaults(defineProps<{ cols?: keyof typeof COLS }>(), { cols: 4 });
</script>

<template>
  <div class="overflow-hidden border-b border-border" data-testid="kpi-strip">
    <!-- The tiles draw their right and bottom lines; the negative margin hides the outer ones. -->
    <div :class="['-mr-px -mb-px grid grid-cols-1 sm:grid-cols-2', COLS[cols]]">
      <slot />
    </div>
  </div>
</template>
