/**
 * The value of a day: null when it is not measured; undefined for a rate or a duration on a day with no turns
 * or calls (a count reads 0 there).
 */
export type DayValue = number | null | undefined;

/** A line of a chart: one value per point. */
export interface LineSeries {
  key: string;
  label: string;
  /** Any CSS colour. */
  color: string;
  width: number;
  /** SVG dash lengths; a solid line without them. */
  dash?: number[];
  values: DayValue[];
}

/** One layer of a stacked bar chart. */
export interface BarSeries {
  key: string;
  label: string;
  color: string;
  values: DayValue[];
}

/** The first points of a chart that hold no measure. */
export interface ChartGap {
  count: number;
  /** Marks their area with it; without one they only read "not measured". */
  text?: string;
}

/** What every chart takes to draw its frame: the same props while its code loads. */
export interface FrameProps {
  /** Text name that sums the chart up. */
  name: string;
  /** Label of each point, oldest first. */
  labels: string[];
  /** Height of the plot, px. */
  height: number;
  /** Top of the value axis. */
  max: number;
  /** A value as the readout and the table write it. */
  format: (value: number) => string;
  /** A value as the axis writes it; `format` without it. */
  axisFormat?: (value: number) => string;
  /** The values are counts: the axis marks whole numbers only. */
  whole?: boolean;
  gap?: ChartGap;
  /** What one point is, in the readout and the table: "Day" without it. */
  pointName?: string;
}

/** A stretch of the plot that is marked, from `from` to `to` (0 to 1 across it). */
export interface ChartSpan {
  from: number;
  to: number;
  /** `episode` is outlined in red; `gap` is a shade with no values. */
  tone: "episode" | "gap";
  /** Text over a gap. */
  label?: string;
}

/** Space of the value labels left of the plot and the air on its right and top, px. */
export const PLOT_MARGIN = { left: 56, right: 8, top: 6, bottom: 4 } as const;

/** The frame part of the props of a chart: the rest must not reach the DOM as attributes. */
export function frameOf(props: FrameProps): FrameProps {
  const { name, labels, height, max, format, gap, pointName } = props;
  return { name, labels, height, max, format, gap, pointName };
}

/** The values the axis marks: the two ends and the middle, when it can be written. */
export function axisTicks(max: number, whole?: boolean): number[] {
  const middle = max / 2;
  return whole && !Number.isInteger(middle) ? [0, max] : [0, middle, max];
}
