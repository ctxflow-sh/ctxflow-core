import type { SignalId } from "./capabilities";

/** The one plain name of each trace-quality metric, on every page and in the API labels (the ids are the slugs of the API). */
export const METRIC_NAME = {
  "retrievals-with-ids": "Retrievals with IDs",
  "tool-calls-linked": "Tool calls linked",
  "turns-rebuilt": "Turns rebuilt",
  "stale-context": "Stale context",
} as const;
export type MetricId = keyof typeof METRIC_NAME;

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
