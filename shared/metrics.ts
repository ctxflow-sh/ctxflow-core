import { z } from "zod";
import { SIGNAL_CATALOG, type SignalId } from "./capabilities";
import { staleContextCoverageSchema } from "./lineage";

/** Metrics of the environment analytics. Single source of the wire contract. */
export const METRIC_IDS = [
  "retrievals-with-ids",
  "tool-calls-linked",
  "turns-rebuilt",
  "stale-context",
] as const;
export type MetricId = (typeof METRIC_IDS)[number];

/** The one plain name of each trace-quality metric, on every page and in the API labels (the ids are the slugs of the API). */
export const METRIC_NAME: Record<MetricId, string> = {
  "retrievals-with-ids": "Retrievals with IDs",
  "tool-calls-linked": "Tool calls linked",
  "turns-rebuilt": "Turns rebuilt",
  "stale-context": "Stale context",
};

/** What one metric is: its text, the unit of its numerator and denominator, and the signals it needs. */
interface MetricSpec {
  label: string;
  unit: string;
  definition: string;
  /** Signals that must be present in the environment; else the metric is `unavailable`. */
  requires: readonly SignalId[];
  /** Why the denominator is 0 (nothing to count in the window); the generic text names the filters. */
  emptyReason?: string;
  /** The environment must have recorded retrieval calls (a real 0 of N when none has ids). */
  needsRetrieval?: true;
}

/** Catalog of the metrics. */
export const METRIC_CATALOG: Record<MetricId, MetricSpec> = {
  "retrievals-with-ids": {
    label: METRIC_NAME["retrievals-with-ids"],
    unit: "retrieval calls and record reads",
    definition:
      "Retrieval calls and record reads that returned at least one item with an id, over all of them. A client and a server call of one retrieval count once and their items may be on either.",
    requires: [],
    needsRetrieval: true,
  },
  "tool-calls-linked": {
    label: METRIC_NAME["tool-calls-linked"],
    unit: "tool calls",
    definition:
      "Tool calls seen by the server (a client and server pair counts once; a tool that returns retrieved items is a tool call) whose turn names a conversation and a user, over all of them.",
    requires: ["identity", "tools"],
    emptyReason:
      "No server tool calls seen. Tools that run inside the agent have no server span, so there is nothing to attribute.",
  },
  "turns-rebuilt": {
    label: METRIC_NAME["turns-rebuilt"],
    unit: "turns",
    definition:
      "Agent turns whose remote client tool calls (span kind CLIENT, MCP or RPC) all have a server twin and whose context items are all resolved, over all agent turns. In-process tools need no twin.",
    requires: ["agent-turns", "tools"],
  },
  "stale-context": {
    label: METRIC_NAME["stale-context"],
    unit: "retrieved items",
    definition:
      "Retrieved items (one per turn and item) whose source was deleted or had another hash than the item when it was retrieved (stale), over the items whose source state is known (current or stale). Items with an unknown or ambiguous state are left out and reported apart in `coverage`: they are never counted as current or as stale. The state is computed at read time from the index writes and source reads.",
    requires: ["retrieval-ids", "source-reads"],
  },
};

/** `from` inclusive and `to` exclusive, ISO 8601: the range every environment view takes. */
export const rangeFields = {
  from: z.iso.datetime({ offset: true }),
  to: z.iso.datetime({ offset: true }),
};

/** True when `from` is before `to`. */
export const rangeOrdered = (q: { from: string; to: string }): boolean =>
  new Date(q.from) < new Date(q.to);

/** The issue of a range whose `from` is not before `to`. */
export const RANGE_ORDER_ISSUE = {
  message: "`from` must be before `to`",
  path: ["from"],
};

/**
 * The `agent` filter: the id of an agent as the agents list names it (`AgentRef.id`), which is the
 * agent name (`gen_ai.agent.name`) of its turn spans, else their agent key. An agent has no row of its own, so the id is that text.
 */
export const agentFilterSchema = z.string().min(1).max(1024).optional();

/** Query of `GET /api/environments/:environmentId/metrics`: `from` inclusive, `to` exclusive. */
export const metricsQuerySchema = z
  .object({
    ...rangeFields,
    agent: agentFilterSchema,
  })
  .refine(rangeOrdered, RANGE_ORDER_ISSUE);
export type MetricsQuery = z.infer<typeof metricsQuerySchema>;

/** One metric as a numerator and a denominator; the ratio is a convenience, never the only figure. */
const metricResultSchema = z.object({
  id: z.enum(METRIC_IDS),
  label: z.string(),
  unit: z.string(),
  definition: z.string(),
  /**
   * `available`: every counted unit has a known state. `partial`: the figures cover the known
   * units only (see `coverage`). `unavailable`: a signal it needs is missing, or no unit is known
   * (see `reason`); the figures are then null, never 0.
   */
  status: z.enum(["available", "partial", "unavailable"]),
  numerator: z.number().nullable(),
  denominator: z.number().nullable(),
  /** Null when the denominator is 0 or the metric is unavailable. */
  ratio: z.number().nullable(),
  /** Why the metric is unavailable or partial, or why a ratio is missing; null otherwise. */
  reason: z.string().nullable(),
  /** The integration that unlocks the metric (or its missing part); null when none helps or nothing is missing. */
  unlockedBy: z.string().nullable(),
  /** What is known and what is not (stale context only); null for the metrics that count every unit. */
  coverage: staleContextCoverageSchema.nullable(),
});
export type MetricResult = z.infer<typeof metricResultSchema>;

/** Response of `GET /api/environments/:environmentId/metrics`. */
export const environmentMetricsSchema = z.object({
  environmentId: z.string(),
  /** The filters applied (ISO 8601 times, event time of the turn). */
  range: z.object({ from: z.string(), to: z.string() }),
  /** The `agent` filter as given (the agent's id); null when none. */
  agentId: z.string().nullable(),
  metrics: z.array(metricResultSchema),
});
export type EnvironmentMetrics = z.infer<typeof environmentMetricsSchema>;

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
    .map((s) => `${SIGNAL_CATALOG[s].name}: ${SIGNAL_CATALOG[s].unlockedBy}`)
    .join("; ");
}

/** Reason text of a metric that needs signals the environment lacks. */
export function missingSignalsReason(missing: readonly SignalId[]): string {
  return `Needs ${missing
    .map((s) => `${SIGNAL_CATALOG[s].name} (${SIGNAL_CATALOG[s].unlockedBy})`)
    .join("; ")}`;
}
