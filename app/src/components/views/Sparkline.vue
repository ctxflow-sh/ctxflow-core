<script setup lang="ts">
/** A tiny line of daily counts, oldest first, in the current text colour; decorative. */
import { computed } from "vue";
const props = defineProps<{ values: number[] }>();

const W = 64;
const H = 18;
const points = computed(() => {
  const max = Math.max(1, ...props.values);
  const step = props.values.length > 1 ? W / (props.values.length - 1) : 0;
  return props.values
    .map(
      (v, i) =>
        `${(i * step).toFixed(1)},${(H - 2 - (v / max) * (H - 4)).toFixed(1)}`,
    )
    .join(" ");
});
const last = computed(
  () => points.value.split(" ").at(-1)?.split(",") ?? ["0", "0"],
);
</script>

<template>
  <svg
    :width="W"
    :height="H"
    :viewBox="`0 0 ${W} ${H}`"
    class="overflow-visible"
    aria-hidden="true"
  >
    <polyline
      :points="points"
      fill="none"
      stroke="currentColor"
      stroke-width="1.5"
      stroke-linejoin="round"
      stroke-linecap="round"
    />
    <circle :cx="last[0]" :cy="last[1]" r="2" fill="currentColor" />
  </svg>
</template>
