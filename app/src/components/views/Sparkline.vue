<script setup lang="ts">
/**
 * A tiny line of daily figures, oldest first, in the current text colour; decorative. A null is a day with no
 * figure: the line joins its neighbours. Without `max` the line is scaled to its largest value.
 */
import { computed } from "vue";
const props = withDefaults(
  defineProps<{ values: (number | null)[]; max?: number; width?: number }>(),
  { max: undefined, width: 64 },
);

const H = 18;
const points = computed(() => {
  const max =
    props.max ?? Math.max(1, ...props.values.filter((v) => v !== null));
  const step =
    props.values.length > 1 ? props.width / (props.values.length - 1) : 0;
  return props.values.flatMap((v, i) =>
    v === null
      ? []
      : [
          {
            x: (i * step).toFixed(1),
            y: (H - 2 - (v / max) * (H - 4)).toFixed(1),
          },
        ],
  );
});
const last = computed(() => points.value.at(-1));
</script>

<template>
  <svg
    :width="width"
    :height="H"
    :viewBox="`0 0 ${width} ${H}`"
    class="overflow-visible"
    aria-hidden="true"
  >
    <polyline
      :points="points.map((p) => `${p.x},${p.y}`).join(' ')"
      fill="none"
      stroke="currentColor"
      stroke-width="1.5"
      stroke-linejoin="round"
      stroke-linecap="round"
    />
    <circle v-if="last" :cx="last.x" :cy="last.y" r="2" fill="currentColor" />
  </svg>
</template>
