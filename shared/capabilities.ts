import { z } from "zod";

/** Signals, in order. Single source of the signal ids. */
export const SIGNALS = [
  "agent-turns",
  "identity",
  "tools",
  "retrieval-ids",
  "item-metadata",
  "item-hash",
  "usage",
  "ingestion",
  "index-writes",
  "source-reads",
  "target-system",
] as const;
export type SignalId = (typeof SIGNALS)[number];

/** What each signal is and the integration that unlocks it. */
export const SIGNAL_CATALOG: Record<
  SignalId,
  {
    name: string;
    /** The integration that unlocks it; for a signal this version does not collect, the release that brings it. */
    unlockedBy: string;
    /** False when this version of the core never records the signal. */
    collected: boolean;
  }
> = {
  "agent-turns": {
    collected: true,
    name: "Turn",
    unlockedBy:
      "Agent spans (OTel GenAI invoke_agent, OpenInference AGENT/CHAIN, ctxflow-otel agent.turn)",
  },
  identity: {
    collected: true,
    name: "Identity",
    unlockedBy: "session.id / gen_ai.conversation.id and user.id on the spans",
  },
  tools: {
    collected: true,
    name: "Tools",
    unlockedBy:
      "Tool spans (execute_tool, OpenInference TOOL, ctxflow-otel tool calls)",
  },
  "retrieval-ids": {
    collected: true,
    name: "Retrieval with IDs",
    unlockedBy: "Retriever spans with document.id and score",
  },
  "item-metadata": {
    collected: true,
    name: "Item metadata",
    unlockedBy: "document.metadata on the retriever spans (the source_id keys)",
  },
  "item-hash": {
    collected: true,
    name: "Item content hash",
    unlockedBy:
      "Item text hashes (ctxflow.retrieval.item_hashes) from the ctxflow SDK, or the text of the retrieved documents (retrieval.documents.{i}.document.content) on the retriever spans",
  },
  usage: {
    collected: false,
    name: "Usage",
    unlockedBy:
      "Not collected by this version: the context-usage judgement was removed, and ctxflow.usage spans are accepted and ignored",
  },
  ingestion: {
    collected: false,
    name: "Ingestion",
    unlockedBy:
      "Not collected by this version as a signal of its own: the ingest.* spans of the ctxflow SDK count as index writes and source reads",
  },
  "index-writes": {
    collected: true,
    name: "Index writes",
    unlockedBy:
      "ingest.upsert spans of the ctxflow SDK in your ingestion (chunk ids, source ids, text hashes). An ingest.* span is a step with a known name; a generic step (ctxflow.step.name) does not count: it records derivation, not the state of an index",
  },
  "source-reads": {
    collected: true,
    name: "Source reads",
    unlockedBy:
      "ingest.parse spans of the ctxflow SDK in your ingestion (source id, version, hash); a data.write span (a record write) counts too. An ingest.* span is a step with a known name; a generic step (ctxflow.step.name) does not count: it records derivation, not the state of a source",
  },
  "target-system": {
    collected: false,
    name: "Target system",
    unlockedBy:
      "Not collected by this version: there is no target-system connector",
  },
};

/** Params of `GET /api/environments/:environmentId/capabilities`. */
export const capabilitiesParamsSchema = z.object({
  environmentId: z.string().min(1),
});

/** Units that carry the signal over units that could: "3 of 5". Never a percentage. */
const signalCoverageSchema = z.object({
  numerator: z.number().int(),
  denominator: z.number().int(),
});

/** What a signal enables: a metric, an omission kind or a view, by its catalog id. */
const signalUnlockSchema = z.object({
  kind: z.enum(["metric", "omission", "view"]),
  id: z.string(),
  label: z.string(),
});
export type SignalUnlock = z.infer<typeof signalUnlockSchema>;

/**
 * `active`: arriving. `stopped`: an agent-side signal (identity to item content hash) seen, then silent while turns keep arriving (the last
 * time it was seen is over 7 days before the last turn). `never_seen`: collected, never arrived.
 * `not_collected`: this version of the core never records it.
 */
const signalStateSchema = z.enum([
  "active",
  "stopped",
  "never_seen",
  "not_collected",
]);
export type SignalState = z.infer<typeof signalStateSchema>;

/** Signals that can be `stopped`: the agent-side ones, which arrive with every turn they cover. */
export const STOPPABLE_SIGNALS: readonly SignalId[] = [
  "identity",
  "tools",
  "retrieval-ids",
  "item-metadata",
  "item-hash",
];

/** A signal is `stopped` when its last event is more than this many days before the last turn. */
export const STOPPED_AFTER_DAYS = 7;

const signalCapabilitySchema = z.object({
  signal: z.enum(SIGNALS),
  name: z.string(),
  present: z.boolean(),
  /** ISO 8601, event time; null while the signal is absent, or present but its rows carry no time. */
  firstSeen: z.string().nullable(),
  lastSeen: z.string().nullable(),
  /** Null when the signal has no denominator or is absent (the reader must not show 0 %). */
  coverage: signalCoverageSchema.nullable(),
  /** The integration that unlocks the signal; null whenever it is present (also when `stopped`). */
  unlockedBy: z.string().nullable(),
  /** False for usage, ingestion and target system: this version of the core never records them. */
  collected: z.boolean(),
  state: signalStateSchema,
  /** Whole days between this signal's `lastSeen` and the last turn; only when `stopped`. */
  stoppedDaysAgo: z.number().int().nullable(),
  /** Index writes and source reads arrive only when the ingestion runs: a quiet ingestion is not a stopped one. */
  emitsOnChange: z.boolean(),
  /** Section of the guide that explains the integration; null when it is active or has none. */
  docsPath: z.string().nullable(),
  /** Metrics, omission kinds and views that need this signal, derived from the catalogs. */
  unlocks: z.array(signalUnlockSchema),
});
export type SignalCapability = z.infer<typeof signalCapabilitySchema>;

/**
 * Why the ingest left an attribute out instead of rejecting the request: `unknown_key`, a
 * `ctxflow.*` key this core does not know (an SDK newer than the core); `over_limit`, past a limit
 * of the ingest (attributes per list, key length, value size, array length), or a URL attribute whose value is not a string.
 */
export const IGNORED_ATTRIBUTE_REASONS = ["unknown_key", "over_limit"] as const;

export type IgnoredAttributeReason = (typeof IGNORED_ATTRIBUTE_REASONS)[number];

/**
 * `environment.ignored_attributes` as the ingest stores it: one bucket per UTC day, per reason the
 * count and the most frequent keys, and when it was written. The column is `{}` until the first write.
 */
export const storedIgnoredSchema = z.object({
  writtenAt: z.iso.datetime(),
  days: z.record(
    z.string().regex(/^\d{4}-\d{2}-\d{2}$/),
    z.partialRecord(
      z.enum(IGNORED_ATTRIBUTE_REASONS),
      z.object({
        count: z.number().int().min(0),
        keys: z.record(z.string(), z.number().int().min(0)),
      }),
    ),
  ),
});

/** `environment.ignored_attributes` as the API returns it: the stored buckets, or `{}` before the first write. */
export const ignoredAttributesSchema = storedIgnoredSchema.or(
  z.object({}).strict(),
);

/**
 * Limits of the ingest past which an attribute is left out: attributes per list (span,
 * event, link, resource, scope; the OTel SDK default), characters of a key, characters of a string
 * of a value the ledger keeps, items of a list in such a value.
 */
export const ATTRIBUTE_LIMITS = {
  perList: 128,
  keyChars: 256,
  valueChars: 8192,
  listItems: 10_000,
} as const;

/** Days the ignored attributes are counted over. */
export const IGNORED_ATTRIBUTES_DAYS = 7;
/** Most frequent ignored keys returned. */
export const IGNORED_TOP_KEYS = 10;

/** One of the most frequent ignored keys. */
const ignoredAttributeKeySchema = z.object({
  /**
   * The key as received, cut to 120 characters. An unknown key is named only when it has the
   * shape of a registry key (`ctxflow.` and `a-z 0-9 _ .`, at most 120 characters), else
   * `ctxflow.<unprintable or invalid>`; another non-printable key is a placeholder too.
   */
  key: z.string(),
  reason: z.enum(IGNORED_ATTRIBUTE_REASONS),
  count: z.number().int(),
});
export type IgnoredAttributeKey = z.infer<typeof ignoredAttributeKeySchema>;

/**
 * Attributes the ingest of an environment left out in the last {@link IGNORED_ATTRIBUTES_DAYS}
 * days. Each process writes its counts at most once a minute, so a count can lag by a minute.
 */
const ignoredAttributesSummarySchema = z.object({
  total: z.number().int(),
  byReason: z.record(z.enum(IGNORED_ATTRIBUTE_REASONS), z.number().int()),
  /** At most {@link IGNORED_TOP_KEYS}, most frequent first. */
  topKeys: z.array(ignoredAttributeKeySchema),
  /** ISO 8601: the last time some were counted; null when none in the period. */
  lastSeen: z.string().nullable(),
});
export type IgnoredAttributesSummary = z.infer<
  typeof ignoredAttributesSummarySchema
>;

/** What the core derives from rows it already keeps, with no S-signal of its own (no DB enum). */
export const DERIVED_CAPABILITY_IDS = [
  "calls",
  "record_reads",
  "record_writes",
] as const;
export type DerivedCapabilityId = (typeof DERIVED_CAPABILITY_IDS)[number];

/** Each derived capability: the group of Data received it belongs to, its name and what unlocks it. */
export const DERIVED_CAPABILITIES: Record<
  DerivedCapabilityId,
  { side: "agent" | "ingestion"; name: string; unlockedBy: string }
> = {
  calls: {
    side: "agent",
    name: "Calls (HTTP, DB, MCP)",
    unlockedBy:
      "HTTP, database or MCP spans on the agent (OTel client and server spans with http.request.method, db.system.name or an MCP method)",
  },
  record_reads: {
    side: "agent",
    name: "Record reads",
    unlockedBy:
      "Tool spans that return records: a retriever or tool span with ctxflow.data.source and the record ids",
  },
  record_writes: {
    side: "ingestion",
    name: "Record writes",
    unlockedBy:
      "data.write spans of the ctxflow SDK (ctxflow.data.source and the record ids written); they come from the pipeline that writes the data",
  },
};

/** A capability derived from the rows of calls, record items or record writes (see {@link DERIVED_CAPABILITIES}). */
const derivedCapabilitySchema = z.object({
  id: z.enum(DERIVED_CAPABILITY_IDS),
  name: z.string(),
  /** The group of the Data received page it belongs to. */
  side: z.enum(["agent", "ingestion"]),
  /**
   * Calls and record reads look only at the newest 5000 spans (or activity spans) of the
   * environment: `false` means "not seen in the newest 5000", not "never seen".
   */
  present: z.boolean(),
  /** ISO 8601, event time of the latest row; null while absent or when the rows carry no time. */
  lastSeen: z.string().nullable(),
  /** The integration that unlocks it; null whenever it is present. */
  unlockedBy: z.string().nullable(),
});
export type DerivedCapability = z.infer<typeof derivedCapabilitySchema>;

/** Response of `GET /api/environments/:environmentId/capabilities`: always every signal. */
export const environmentCapabilitiesSchema = z.object({
  environmentId: z.string(),
  signals: z.array(signalCapabilitySchema),
  /** Calls, record reads and record writes: derived rows, always the three of them. */
  derived: z.array(derivedCapabilitySchema),
  /** Attributes the ingest left out in the last {@link IGNORED_ATTRIBUTES_DAYS} days. */
  ignoredAttributes: ignoredAttributesSummarySchema,
});
export type EnvironmentCapabilities = z.infer<
  typeof environmentCapabilitiesSchema
>;

/** {@link IgnoredAttributesSummary} when nothing was ignored. */
export function noIgnoredAttributes(): IgnoredAttributesSummary {
  return {
    total: 0,
    byReason: { unknown_key: 0, over_limit: 0 },
    topKeys: [],
    lastSeen: null,
  };
}
