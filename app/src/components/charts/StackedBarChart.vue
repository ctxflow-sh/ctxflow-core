<script setup lang="ts">
/** One bar per point, its series stacked from the bottom in the order given. */
import VisAxis from "@unovis/vue/components/axis";
import VisStackedBar from "@unovis/vue/components/stacked-bar";
import VisXYContainer from "@unovis/vue/containers/xy-container";
import { computed } from "vue";
import ChartFrame from "./ChartFrame.vue";
import {
  axisTicks,
  frameOf,
  PLOT_MARGIN,
  type BarSeries,
  type FrameProps,
} from "./types";

const props = defineProps<FrameProps & { series: BarSeries[] }>();

const points = computed(() => props.labels.map((_, i) => ({ i })));
const x = (d: { i: number }): number => d.i;
const stacks = computed(() =>
  props.series.map(
    (s) =>
      (d: { i: number }): number =>
        s.values[d.i] ?? 0,
  ),
);
const color = (_: unknown, i: number): string => props.series[i]?.color ?? "";
</script>

<template>
  <ChartFrame v-bind="frameOf(props)" :series="series" slotted>
    <VisXYContainer
      :height="props.height"
      :margin="PLOT_MARGIN"
      :auto-margin="false"
      :duration="0"
      :x-domain="[-0.5, labels.length - 0.5]"
      :y-domain="[0, max]"
    >
      <!-- A new set of series is a new component: its accessors are read once per layer. -->
      <VisStackedBar
        :key="series.map((s) => s.key).join()"
        :data="points"
        :x="x"
        :y="stacks"
        :color="color"
        :data-step="1"
        :bar-padding="0.2"
        :rounded-corners="false"
      />
      <VisAxis
        type="y"
        :tick-values="axisTicks(max, whole)"
        :tick-format="(v: number | Date) => (axisFormat ?? format)(Number(v))"
        :tick-line="false"
        :domain-line="false"
      />
    </VisXYContainer>
  </ChartFrame>
</template>
