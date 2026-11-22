import { z } from "zod";
import { SIGNAL_CATALOG, type SignalId } from "./capabilities";

/** Metrics of the usage analytics (M07, core-architecture P8). Single source of the wire contract. */
export const METRIC_IDS = [
  "M3",
  "M4",
  "M5",
  "M8",
  "M8_SCORED",
  "M8_COMPLETE",
] as const;
export type MetricId = (typeof METRIC_IDS)[number];

/** What one metric is: its text, the unit of its numerator and denominator, and the signals it needs. */
interface MetricSpec {
  label: string;
  unit: string;
  definition: string;
  /** Signals (S1-S11) that must be present in the environment; else the metric is `unavailable`. */
  requires: readonly SignalId[];
}

/** Catalog of the metrics. Wording: "no overlap detected", never "ignored" (precision unknown). */
export const METRIC_CATALOG: Record<MetricId, MetricSpec> = {
  M3: {
    label: "Retrieval calls with identified items",
    unit: "retrieval calls",
    definition:
      "Retrieval calls that returned at least one item with an id, over all retrieval calls.",
    requires: ["S4"],
  },
  M4: {
    label: "Tool calls attributed to a user and a conversation",
    unit: "tool calls",
    definition:
      "Server tool calls whose turn names a conversation and a user, over all server tool calls.",
    requires: ["S2", "S3"],
  },
  M5: {
    label: "Turns reconstructed",
    unit: "turns",
    definition:
      "Agent turns whose client tool calls all have a server counterpart and whose context items are all resolved, over all agent turns.",
    requires: ["S1", "S3"],
  },
  M8: {
    label: "Retrieved context with overlap detected in the answer",
    unit: "scored items",
    definition:
      "Scored context items whose text overlaps the answer (lexical-overlap-v1, 3-grams, threshold 0.2), over all scored items, in turns whose usage assessment is complete. The rest is 'no overlap detected', not 'ignored': the precision against human judgment is unknown.",
    requires: ["S7"],
  },
  M8_SCORED: {
    label: "Retrieved items scored for usage",
    unit: "context items",
    definition:
      "Context items of the turn that the usage evaluator scored, over all context items of the turn, in turns whose usage assessment is complete.",
    requires: ["S4", "S7"],
  },
  M8_COMPLETE: {
    label: "Turns with a complete usage assessment",
    unit: "turns",
    definition:
      "Turns whose usage assessment reports all the retrievals, over turns with a usage assessment. A turn that does not say it is complete counts as incomplete and is left out of M8.",
    requires: ["S7"],
  },
};

/** Query of `GET /api/environments/:environmentId/metrics`: `from` inclusive, `to` exclusive. */
export const metricsQuerySchema = z
  .object({
    from: z.iso.datetime({ offset: true }).optional(),
    to: z.iso.datetime({ offset: true }).optional(),
    /** Id of the agent (`agent.id` of the conversations list). */
    agent: z.coerce.number().int().positive().optional(),
  })
  .refine(
    (q) =>
      q.from === undefined ||
      q.to === undefined ||
      new Date(q.from) < new Date(q.to),
    { message: "`from` must be before `to`", path: ["from"] },
  );
export type MetricsQuery = z.infer<typeof metricsQuerySchema>;

/** One metric as a numerator and a denominator; the ratio is a convenience, never the only figure. */
export interface MetricResult {
  id: MetricId;
  label: string;
  unit: string;
  definition: string;
  /** `unavailable`: a signal it needs is missing (see `reason`); the figures are then null, never 0. */
  status: "available" | "unavailable";
  numerator: number | null;
  denominator: number | null;
  /** Null when the denominator is 0 or the metric is unavailable. */
  ratio: number | null;
  /** Why the metric is unavailable, or why a ratio is missing; null otherwise. */
  reason: string | null;
}

/** Response of `GET /api/environments/:environmentId/metrics`. */
export interface EnvironmentMetrics {
  environmentId: string;
  /** The filters applied (ISO 8601 times, event time of the turn). */
  range: { from: string | null; to: string | null };
  agentId: number | null;
  metrics: MetricResult[];
}

/** Reason text of a metric that needs signals the environment lacks. */
export function missingSignalsReason(missing: readonly SignalId[]): string {
  return `Needs ${missing
    .map(
      (s) => `${s} ${SIGNAL_CATALOG[s].name} (${SIGNAL_CATALOG[s].unlockedBy})`,
    )
    .join("; ")}`;
}
