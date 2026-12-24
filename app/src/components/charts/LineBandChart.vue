<script setup lang="ts">
/**
 * Lines over equal steps, with an optional band between two of them. A null value breaks the line and the
 * band. Each line carries `data-testid="<testidPrefix>-<key>"` when a prefix is given.
 */
import { CurveType } from "@unovis/ts/types/curve";
import VisArea from "@unovis/vue/components/area";
import VisAxis from "@unovis/vue/components/axis";
import VisLine, { VisLineSelectors } from "@unovis/vue/components/line";
import VisXYContainer from "@unovis/vue/containers/xy-container";
import { computed } from "vue";
import ChartFrame from "./ChartFrame.vue";
import { PLOT_MARGIN, type FrameProps, type LineSeries } from "./types";

const props = defineProps<
  FrameProps & {
    series: LineSeries[];
    band?: {
      lower: (number | null)[];
      upper: (number | null)[];
      color: string;
    };
    testidPrefix?: string;
  }
>();

interface Point {
  i: number;
  value: number | undefined;
}

const lines = computed(() =>
  props.series.map((s) => ({
    ...s,
    points: s.values.map((v, i): Point => ({ i, value: v ?? undefined })),
    // Always an object: the library reads its keys.
    attributes:
      props.testidPrefix === undefined
        ? {}
        : {
            [VisLineSelectors.line]: {
              "data-testid": `${props.testidPrefix}-${s.key}`,
            },
          },
  })),
);

interface Span {
  i: number;
  lower: number;
  upper: number;
}

/** The runs of days that have both ends of the band: it never crosses a day without them. */
const bands = computed(() => {
  const runs: Span[][] = [[]];
  props.band?.lower.forEach((lower, i) => {
    const upper = props.band?.upper[i];
    if (lower === null || upper === null || upper === undefined) runs.push([]);
    else runs.at(-1)?.push({ i, lower, upper });
  });
  return runs.filter((run) => run.length > 1);
});

const x = (d: { i: number }): number => d.i;
const value = (d: Point): number | undefined => d.value;
const thickness = (d: Span): number => d.upper - d.lower;
const lower = (d: Span): number => d.lower;
</script>

<template>
  <ChartFrame v-bind="props" :series="series">
    <VisXYContainer
      :height="props.height"
      :margin="PLOT_MARGIN"
      :auto-margin="false"
      :duration="0"
      :x-domain="[0, Math.max(1, labels.length - 1)]"
      :y-domain="[0, max]"
    >
      <VisArea
        v-for="run in bands"
        :key="run[0]?.i"
        :data="run"
        :x="x"
        :y="thickness"
        :baseline="lower"
        :color="band?.color"
        :opacity="0.13"
        :curve-type="CurveType.Linear"
      />
      <VisLine
        v-for="l in lines"
        :key="l.key"
        :data="l.points"
        :x="x"
        :y="value"
        :color="l.color"
        :line-width="l.width"
        :line-dash-array="l.dash"
        :attributes="l.attributes"
        :curve-type="CurveType.Linear"
      />
      <VisAxis
        type="y"
        :tick-values="[0, max / 2, max]"
        :tick-format="(v: number | Date) => format(Number(v))"
        :tick-line="false"
        :domain-line="false"
      />
    </VisXYContainer>
  </ChartFrame>
</template>
