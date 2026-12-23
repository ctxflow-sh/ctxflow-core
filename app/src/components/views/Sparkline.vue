<script setup lang="ts">
/**
 * A tiny line of daily figures, oldest first, in the current text colour; decorative. A null is a day with no
 * figure: the line breaks there. Without `max` the line is scaled to its largest value.
 */
import { computed } from "vue";
const props = defineProps<{ values: (number | null)[]; max?: number }>();

const W = 64;
const H = 18;
/** The runs of consecutive days with a figure, as SVG points. */
const runs = computed(() => {
  const max =
    props.max ?? Math.max(1, ...props.values.filter((v) => v !== null));
  const step = props.values.length > 1 ? W / (props.values.length - 1) : 0;
  const out: { x: string; y: string }[][] = [[]];
  props.values.forEach((v, i) => {
    if (v === null) out.push([]);
    else
      out.at(-1)?.push({
        x: (i * step).toFixed(1),
        y: (H - 2 - (v / max) * (H - 4)).toFixed(1),
      });
  });
  return out.filter((run) => run.length > 0);
});
const last = computed(() => runs.value.at(-1)?.at(-1));
</script>

<template>
  <svg
    :width="W"
    :height="H"
    :viewBox="`0 0 ${W} ${H}`"
    class="overflow-visible"
    aria-hidden="true"
  >
    <template v-for="(run, i) in runs" :key="i">
      <polyline
        v-if="run.length > 1"
        :points="run.map((p) => `${p.x},${p.y}`).join(' ')"
        fill="none"
        stroke="currentColor"
        stroke-width="1.5"
        stroke-linejoin="round"
        stroke-linecap="round"
      />
      <circle
        v-else
        :cx="run[0]?.x"
        :cy="run[0]?.y"
        r="1.25"
        fill="currentColor"
      />
    </template>
    <circle v-if="last" :cx="last.x" :cy="last.y" r="2" fill="currentColor" />
  </svg>
</template>
