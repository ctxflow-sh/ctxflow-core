<script setup lang="ts">
/**
 * A chart before its values or its code are here: same height, its real axis labels and a shape that
 * pulses where the values go. The shape shows only after a short wait.
 */
import Pulse from "@/components/views/Pulse.vue";
import ChartAxisLabels from "./ChartAxisLabels.vue";
import { PLOT_MARGIN } from "./types";

defineOptions({ inheritAttrs: false });

defineProps<{ height: number; labels: string[] }>();
</script>

<template>
  <div class="pl-2.5" data-testid="chart-placeholder">
    <div
      class="relative border-y border-border"
      :style="{
        height: `${height}px`,
        marginLeft: `${PLOT_MARGIN.left}px`,
        marginRight: `${PLOT_MARGIN.right}px`,
      }"
    >
      <Pulse class="absolute! inset-x-0 bottom-0 h-7/10" />
    </div>
    <ChartAxisLabels :labels="labels" />
  </div>
</template>
