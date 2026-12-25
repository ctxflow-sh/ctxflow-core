<script setup lang="ts">
/** The names of the series of a chart beside their colours, two to a line. */
defineProps<{
  /** What the series are ("Models"). */
  label: string;
  series: ReadonlyArray<{ key: string; label: string; color: string }>;
}>();
</script>

<template>
  <ul class="grid grid-cols-2 gap-x-3 text-xs" :aria-label="label">
    <li
      v-for="s in series"
      :key="s.key"
      class="flex min-w-0 items-center gap-1.5"
    >
      <span
        class="h-0.5 w-3 shrink-0"
        :style="{ background: s.color }"
        aria-hidden="true"
      />
      <span class="truncate" :title="s.label">{{ s.label }}</span>
    </li>
  </ul>
</template>
