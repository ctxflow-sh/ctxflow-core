<script setup lang="ts">
/**
 * A grid of {@link KpiTile}s separated by 1 px lines, edge to edge. One column on a phone; `cols` of 1
 * stays one column, any other value gives two from `sm` and `cols` from `lg`. `compact` is one row of
 * six from `sm`.
 */
const COLS = {
  1: "",
  2: "sm:grid-cols-2 lg:grid-cols-2",
  3: "sm:grid-cols-2 lg:grid-cols-3",
  4: "sm:grid-cols-2 lg:grid-cols-4",
  5: "sm:grid-cols-2 lg:grid-cols-5",
  6: "sm:grid-cols-2 lg:grid-cols-6",
} as const;

withDefaults(
  defineProps<{
    cols?: keyof typeof COLS;
    /** One short row: three columns on a phone, six from `sm`. */
    compact?: boolean;
  }>(),
  { cols: 4, compact: false },
);
</script>

<template>
  <div class="overflow-hidden border-b border-border" data-testid="kpi-strip">
    <!-- The tiles draw their right and bottom lines; the negative margin hides the outer ones. -->
    <div
      :class="[
        '-mr-px -mb-px grid',
        compact ? 'grid-cols-3 sm:grid-cols-6' : ['grid-cols-1', COLS[cols]],
      ]"
    >
      <slot />
    </div>
  </div>
</template>
