/**
 * What a latency chart measures and the lines it can draw: thickness and dash tell each apart without its
 * colour.
 */
import type {
  AnalyticsAppliedWindow as AppliedWindow,
  AnalyticsFigureBodyLatency as LatencyFigure,
  AnalyticsLatency as Latency,
} from "@/generated/api/types.gen";

export const LATENCY_LINES = [
  {
    key: "avg",
    label: "Average",
    field: "avgMs",
    color: "var(--series-1)",
    width: 2.5,
    dash: undefined,
  },
  {
    key: "min",
    label: "Min",
    field: "minMs",
    color: "var(--series-1)",
    width: 1,
    dash: undefined,
  },
  {
    key: "max",
    label: "Max",
    field: "maxMs",
    color: "var(--series-1)",
    width: 1.6,
    dash: [9, 3, 2, 3],
  },
  {
    key: "p95",
    label: "p95",
    field: "p95Ms",
    color: "var(--series-2)",
    width: 1.6,
    dash: [6, 4],
  },
  {
    key: "p99",
    label: "p99",
    field: "p99Ms",
    color: "var(--series-3)",
    width: 1.6,
    dash: [2, 3],
  },
] as const satisfies ReadonlyArray<{
  key: string;
  label: string;
  field: keyof Latency;
  color: string;
  width: number;
  dash: number[] | undefined;
}>;

export type LatencyLineKey = (typeof LATENCY_LINES)[number]["key"];

/** The lines on when a page opens: the percentiles are asked for. */
export const DEFAULT_LATENCY_LINES: LatencyLineKey[] = ["avg", "min", "max"];

/** What a latency chart measures, and the words for it. */
export const LATENCY_METRICS = {
  turn: {
    title: "Turn",
    units: "turns",
    unit: "turn",
    what: "the turns",
  },
  "model-call": {
    title: "Model call",
    units: "calls",
    unit: "model call",
    what: "the model calls",
  },
  "tool-call": {
    title: "Tool call",
    units: "calls",
    unit: "tool call",
    what: "the tool calls",
  },
  "app-call": {
    title: "HTTP, DB and MCP call",
    units: "calls",
    unit: "HTTP, DB or MCP call",
    what: "the app calls",
  },
} as const;

export type LatencyMetric = keyof typeof LATENCY_METRICS;

/** The metrics Overview switches between. */
export const OVERVIEW_LATENCY_METRICS = [
  "turn",
  "model-call",
  "tool-call",
] as const satisfies readonly LatencyMetric[];

export type OverviewLatencyMetric = (typeof OVERVIEW_LATENCY_METRICS)[number];

/** What a latency chart takes of a metric read. */
export interface LatencyData {
  window: AppliedWindow;
  total: { startedOutside: number; latency: LatencyFigure };
  days: ReadonlyArray<{ day: string; latency: Latency | null }>;
}
