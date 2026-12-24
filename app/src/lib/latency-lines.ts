/** The lines a latency chart can draw; they differ by their dash as well as by their colour. */
import type { AnalyticsLatency as Latency } from "@/generated/api/types.gen";

export const LATENCY_LINES = [
  {
    key: "avg",
    label: "Average",
    field: "avgMs",
    color: "var(--series-1)",
    width: 2.5,
    dash: undefined,
    stroke: "solid",
  },
  {
    key: "min",
    label: "Min",
    field: "minMs",
    color: "var(--series-1)",
    width: 1,
    dash: undefined,
    stroke: "solid",
  },
  {
    key: "max",
    label: "Max",
    field: "maxMs",
    color: "var(--series-1)",
    width: 1,
    dash: undefined,
    stroke: "solid",
  },
  {
    key: "p95",
    label: "p95",
    field: "p95Ms",
    color: "var(--series-2)",
    width: 1.6,
    dash: [6, 4],
    stroke: "dashed",
  },
  {
    key: "p99",
    label: "p99",
    field: "p99Ms",
    color: "var(--series-3)",
    width: 1.6,
    dash: [2, 3],
    stroke: "dotted",
  },
] as const satisfies ReadonlyArray<{
  key: string;
  label: string;
  field: keyof Latency;
  color: string;
  width: number;
  dash: number[] | undefined;
  stroke: "solid" | "dashed" | "dotted";
}>;

export type LatencyLineKey = (typeof LATENCY_LINES)[number]["key"];

/** The lines on when a page opens: the percentiles are asked for. */
export const DEFAULT_LATENCY_LINES: LatencyLineKey[] = ["avg", "min", "max"];

/** What a latency chart measures. */
export type LatencyMetric = "turn" | "model-call";
