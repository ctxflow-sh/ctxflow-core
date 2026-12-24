<script setup lang="ts">
/** Four labels under a plot, spread over its width; known before the values are. */
import { computed } from "vue";
import { PLOT_MARGIN } from "./types";

const props = defineProps<{ labels: string[] }>();

const shown = computed(() => {
  const last = props.labels.length - 1;
  if (last < 0) return [];
  const at = [0, 1, 2, 3].map((i) => Math.round((i * last) / 3));
  return [...new Set(at)].map((i) => props.labels[i]);
});
</script>

<template>
  <div
    class="flex h-[18px] justify-between font-mono text-[11px] leading-[18px] whitespace-nowrap text-muted-foreground"
    :style="{
      paddingLeft: `${PLOT_MARGIN.left}px`,
      paddingRight: `${PLOT_MARGIN.right}px`,
    }"
    aria-hidden="true"
  >
    <span v-for="label in shown" :key="label">{{ label }}</span>
  </div>
</template>
