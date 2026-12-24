/** A line of a chart: one value per point, null where there is none. */
export interface LineSeries {
  key: string;
  label: string;
  /** Any CSS colour. */
  color: string;
  width: number;
  /** SVG dash lengths; a solid line without them. */
  dash?: number[];
  values: (number | null)[];
}

/** One layer of a stacked bar chart. */
export interface BarSeries {
  key: string;
  label: string;
  color: string;
  values: number[];
}

/** The first points of a chart that hold no measure, marked with a text. */
interface ChartGap {
  count: number;
  text: string;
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
  /** A value as the axis, the readout and the table write it. */
  format: (value: number) => string;
  gap?: ChartGap;
}

/** Space of the value labels left of the plot and the air on its right and top, px. */
export const PLOT_MARGIN = { left: 50, right: 8, top: 6, bottom: 4 } as const;
