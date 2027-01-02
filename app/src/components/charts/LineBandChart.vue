<script setup lang="ts">
/**
 * Lines over equal steps, with an optional band between two of them. A null value breaks the line and the
 * band. Each line carries `data-testid="<testidPrefix>-<key>"` when a prefix is given.
 */
import { CurveType } from "@unovis/ts/types/curve";
import VisArea from "@unovis/vue/components/area";
import VisLine, { VisLineSelectors } from "@unovis/vue/components/line";
import VisXYContainer from "@unovis/vue/containers/xy-container";
import { computed } from "vue";
import ChartFrame from "./ChartFrame.vue";
import ValueAxis from "./ValueAxis.vue";
import {
  frameOf,
  PLOT_MARGIN,
  type ChartSpan,
  type DayValue,
  type FrameProps,
  type LineSeries,
} from "./types";

const props = defineProps<
  FrameProps & {
    series: LineSeries[];
    band?: {
      lower: DayValue[];
      upper: DayValue[];
      color: string;
    };
    testidPrefix?: string;
    spans?: ChartSpan[];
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
    if (typeof lower !== "number" || typeof upper !== "number") runs.push([]);
    else runs.at(-1)?.push({ i, lower, upper });
  });
  return runs.filter((run) => run.length > 1);
});

/** One label is one point, in the middle of the plot. */
const xDomain = computed((): [number, number] =>
  props.labels.length > 1 ? [0, props.labels.length - 1] : [-0.5, 0.5],
);

/**
 * The points with no value on either side: no line reaches them, so each gets its own mark. The marks of
 * the lines of one day can sit on each other; the thinner ones are on top and smaller.
 */
const lone = computed(() =>
  props.series.flatMap((s) =>
    s.values.flatMap((v, i) => {
      const before = s.values[i - 1] ?? null;
      const after = s.values[i + 1] ?? null;
      if (typeof v !== "number" || before !== null || after !== null) return [];
      const [from, to] = xDomain.value;
      return [
        {
          key: `${s.key}-${i}`,
          series: s.key,
          color: s.color,
          size: s.width > 2 ? 11 : 7,
          x: (i - from) / (to - from),
          y: 1 - v / props.max,
        },
      ];
    }),
  ),
);

/** A CSS length `at` of the way (0 to 1) through the plot, between its margins. */
const within = (start: number, end: number, at: number): string =>
  `calc(${start}px + (100% - ${start + end}px) * ${at})`;

/** Where a span sits in the plot, in CSS. */
const spanStyle = (s: ChartSpan) => ({
  left: within(PLOT_MARGIN.left, PLOT_MARGIN.right, s.from),
  width: `max(6px, calc((100% - ${PLOT_MARGIN.left + PLOT_MARGIN.right}px) * ${s.to - s.from}))`,
  top: `${PLOT_MARGIN.top}px`,
  bottom: `${PLOT_MARGIN.bottom}px`,
});

const x = (d: { i: number }): number => d.i;
const value = (d: Point): number | undefined => d.value;
const thickness = (d: Span): number => d.upper - d.lower;
const lower = (d: Span): number => d.lower;
</script>

<template>
  <ChartFrame v-bind="frameOf(props)" :series="series">
    <VisXYContainer
      :height="props.height"
      :margin="PLOT_MARGIN"
      :auto-margin="false"
      :duration="0"
      :x-domain="xDomain"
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
      <ValueAxis
        :max="max"
        :whole="whole"
        :format="format"
        :axis-format="axisFormat"
      />
    </VisXYContainer>
    <div
      v-for="(s, i) in spans"
      :key="i"
      class="pointer-events-none absolute flex justify-center overflow-visible"
      :class="
        s.tone === 'episode'
          ? 'border border-destructive bg-destructive/15'
          : 'bg-muted/40'
      "
      :style="spanStyle(s)"
      :data-testid="testidPrefix && `${testidPrefix}-${s.tone}`"
    >
      <span
        v-if="s.label"
        class="mt-4 font-mono text-[11px] whitespace-nowrap text-muted-foreground"
        >{{ s.label }}</span
      >
    </div>
    <span
      v-for="p in lone"
      :key="p.key"
      class="pointer-events-none absolute -translate-x-1/2 -translate-y-1/2 rounded-full ring-1 ring-background"
      :style="{
        left: within(PLOT_MARGIN.left, PLOT_MARGIN.right, p.x),
        top: within(PLOT_MARGIN.top, PLOT_MARGIN.bottom, p.y),
        width: `${p.size}px`,
        height: `${p.size}px`,
        background: p.color,
      }"
      :data-testid="testidPrefix && `${testidPrefix}-${p.series}-point`"
    />
  </ChartFrame>
</template>
