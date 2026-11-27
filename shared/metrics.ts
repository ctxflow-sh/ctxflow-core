import { z } from "zod";
import { SIGNAL_CATALOG, type SignalId } from "./capabilities";
import type { C6Coverage } from "./lineage";

/** Metrics of the usage analytics (M07, core-architecture P8). Single source of the wire contract. */
export const METRIC_IDS = [
  "M3",
  "M4",
  "M5",
  "M8",
  "M8_SCORED",
  "M8_COMPLETE",
  "C6",
] as const;
export type MetricId = (typeof METRIC_IDS)[number];

/** What one metric is: its text, the unit of its numerator and denominator, and the signals it needs. */
interface MetricSpec {
  label: string;
  unit: string;
  definition: string;
  /** Signals (S1-S11) that must be present in the environment; else the metric is `unavailable`. */
  requires: readonly SignalId[];
  /** Why the denominator is 0 when no filter is set (the generic text names the filters). */
  emptyReason?: string;
  /** The environment must have recorded retrieval calls (a real 0 of N when none has ids). */
  needsRetrieval?: true;
}

/** Catalog of the metrics. Wording: "no overlap detected", never "ignored" (precision unknown). */
export const METRIC_CATALOG: Record<MetricId, MetricSpec> = {
  M3: {
    label: "Retrieval calls with identified items",
    unit: "retrieval calls",
    definition:
      "Retrieval calls that returned at least one item with an id, over all retrieval calls. A client and a server call of one retrieval count once and their items may be on either.",
    requires: [],
    needsRetrieval: true,
  },
  M4: {
    label: "Tool calls attributed to a user and a conversation",
    unit: "tool calls",
    definition:
      "Server tool calls (kind tool) whose turn names a conversation and a user, over all server tool calls.",
    requires: ["S2", "S3"],
    emptyReason:
      "No server tool calls seen. Tools that run inside the agent have no server span, so there is nothing to attribute.",
  },
  M5: {
    label: "Turns reconstructed",
    unit: "turns",
    definition:
      "Agent turns whose remote client tool calls (span kind CLIENT, MCP or RPC) all have a server twin and whose context items are all resolved, over all agent turns. In-process tools need no twin.",
    requires: ["S1", "S3"],
  },
  M8: {
    label: "Retrieved context with overlap detected in the answer",
    unit: "scored items",
    definition:
      "Scored context items whose text overlaps the answer (lexical-overlap-v1, 3-grams, threshold 0.2), over all scored items that are linked to a retrieved context item, in turns whose usage assessment is complete. The rest is 'no overlap detected', not 'ignored': the precision against human judgment is unknown. Scored items with no context item are counted apart (`unlinkedAssessments`).",
    requires: ["S4", "S7"],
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
  C6: {
    label: "Retrieved context whose source was no longer the published one",
    unit: "retrieved items",
    definition:
      "Retrieved items (one per turn and item) whose source was deleted or had another hash than the item when it was retrieved (stale), over the items whose source state is known (current or stale). Items with an unknown or ambiguous state are left out and reported apart in `coverage`: they are never counted as current or as stale. The state is computed at read time from the index writes and source reads (S9, S10).",
    requires: ["S4", "S10"],
  },
};

/** `from` inclusive and `to` exclusive, ISO 8601: the range every environment view takes. */
export const rangeFields = {
  from: z.iso.datetime({ offset: true }).optional(),
  to: z.iso.datetime({ offset: true }).optional(),
};

/** True when `from` is before `to`, or one of them is missing. */
export const rangeOrdered = (q: { from?: string; to?: string }): boolean =>
  q.from === undefined ||
  q.to === undefined ||
  new Date(q.from) < new Date(q.to);

/** The issue of a range whose `from` is not before `to`. */
export const RANGE_ORDER_ISSUE = {
  message: "`from` must be before `to`",
  path: ["from"],
};

/** Query of `GET /api/environments/:environmentId/metrics`: `from` inclusive, `to` exclusive. */
export const metricsQuerySchema = z
  .object({
    ...rangeFields,
    /** Id of the agent (`agent.id` of the conversations list). */
    agent: z.coerce.number().int().positive().optional(),
  })
  .refine(rangeOrdered, RANGE_ORDER_ISSUE);
export type MetricsQuery = z.infer<typeof metricsQuerySchema>;

/** One metric as a numerator and a denominator; the ratio is a convenience, never the only figure. */
export interface MetricResult {
  id: MetricId;
  label: string;
  unit: string;
  definition: string;
  /**
   * `available`: every counted unit has a known state. `partial`: the figures cover the known
   * units only (see `coverage`). `unavailable`: a signal it needs is missing, or no unit is known
   * (see `reason`); the figures are then null, never 0.
   */
  status: "available" | "partial" | "unavailable";
  numerator: number | null;
  denominator: number | null;
  /** Null when the denominator is 0 or the metric is unavailable. */
  ratio: number | null;
  /** Why the metric is unavailable or partial, or why a ratio is missing; null otherwise. */
  reason: string | null;
  /** The integration that unlocks the metric (or its missing part); null when none helps or nothing is missing. */
  unlockedBy: string | null;
  /** What is known and what is not (C6 only); null for the metrics that count every unit. */
  coverage: C6Coverage | null;
}

/** Response of `GET /api/environments/:environmentId/metrics`. */
export interface EnvironmentMetrics {
  environmentId: string;
  /** The filters applied (ISO 8601 times, event time of the turn). */
  range: { from: string | null; to: string | null };
  agentId: number | null;
  metrics: MetricResult[];
  /**
   * Scored usage assessments with no retrieved context item behind them, over all scored
   * assessments (any turn): kept out of M8. Null when M8 is unavailable.
   */
  unlinkedAssessments: { numerator: number; denominator: number } | null;
}

/** Reason of a metric that needs retrieval calls the environment has not recorded. */
export const NO_RETRIEVAL_REASON =
  "Needs retrieval calls: none recorded in this environment";

/** Why something cannot be computed and the integration that unlocks it. */
export interface Unavailable {
  reason: string;
  unlockedBy: string | null;
}

/** The integrations that unlock the signals in `missing`, one per line of text. */
export function missingSignalsUnlockedBy(missing: readonly SignalId[]): string {
  return missing
    .map(
      (s) => `${s} ${SIGNAL_CATALOG[s].name}: ${SIGNAL_CATALOG[s].unlockedBy}`,
    )
    .join("; ");
}

/** Reason text of a metric that needs signals the environment lacks. */
export function missingSignalsReason(missing: readonly SignalId[]): string {
  return `Needs ${missing
    .map(
      (s) => `${s} ${SIGNAL_CATALOG[s].name} (${SIGNAL_CATALOG[s].unlockedBy})`,
    )
    .join("; ")}`;
}
