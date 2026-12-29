<script setup lang="ts">
/** A number that eases to its new value (a counter ticking up); it jumps when the user prefers reduced motion. */
import { useMediaQuery } from "@vueuse/core";
import { onBeforeUnmount, ref, watch } from "vue";
import { formatCount } from "@/lib/format";

const props = defineProps<{ value: number }>();

const DURATION_MS = 450;
const reduced = useMediaQuery("(prefers-reduced-motion: reduce)");
const shown = ref(props.value);
/** Bumped on every change: restarts the flash of the number. */
const pulse = ref(0);
let frame: number | undefined;

function stop(): void {
  if (frame !== undefined) cancelAnimationFrame(frame);
  frame = undefined;
}

watch(
  () => props.value,
  (to, from) => {
    stop();
    pulse.value += 1;
    if (reduced.value || to < from) {
      shown.value = to;
      return;
    }
    const began = performance.now();
    const step = (now: number): void => {
      const t = Math.min((now - began) / DURATION_MS, 1);
      shown.value = Math.round(from + (to - from) * (1 - (1 - t) ** 3));
      frame = t < 1 ? requestAnimationFrame(step) : undefined;
    };
    frame = requestAnimationFrame(step);
  },
);
onBeforeUnmount(stop);
</script>

<template>
  <span :key="pulse" class="count-flash tabular-nums" :data-value="value">{{
    formatCount(shown)
  }}</span>
</template>

<style scoped>
.count-flash {
  animation: count-flash 0.6s ease-out;
}
@keyframes count-flash {
  from {
    color: var(--primary);
  }
}
@media (prefers-reduced-motion: reduce) {
  .count-flash {
    animation: none;
  }
}
</style>
