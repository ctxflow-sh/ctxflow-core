<script setup lang="ts">
/** The value axis of a chart: its labels and the grid lines, without ticks or a line of its own. */
import VisAxis from "@unovis/vue/components/axis";
import { axisTicks, type FrameProps } from "./types";

defineProps<Pick<FrameProps, "max" | "whole" | "format" | "axisFormat">>();
</script>

<template>
  <VisAxis
    type="y"
    :tick-values="axisTicks(max, whole)"
    :tick-format="(v: number | Date) => (axisFormat ?? format)(Number(v))"
    :tick-line="false"
    :domain-line="false"
  />
</template>
