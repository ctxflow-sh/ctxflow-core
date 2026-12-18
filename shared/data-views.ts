/**
 * The "data side" views of an environment: the contract of their endpoints, one definition
 * for the server and the web. Sections: base (figures, range, catalog), index health, sources.
 * Every figure is a `Figure<T>` with a `status`: a missing signal is `unavailable` with
 * `value: null`, never 0. Ratios are computed by the API (no arithmetic in the UI).
 */
import { z } from "zod";
import { pageQuerySchema } from "./agent-read";
import { OBSERVER_LEVELS, versionFactsSchema } from "./lineage";
import { signalGuidePath } from "./docs";
import {
  SIGNAL_CATALOG,
  type SignalId,
  type SignalUnlock,
} from "./capabilities";
import {
  METRIC_CATALOG,
  RANGE_ORDER_ISSUE,
  rangeFields,
  rangeOrdered,
} from "./metrics";
import { OMISSION_CATALOG } from "./omissions";
import {
  appliedWindowSchema,
  checkWindow,
  operationViewSchema,
  windowFields,
} from "./call-operations";

// ---------------------------------------------------------------------------------------------
// Base
// ---------------------------------------------------------------------------------------------

export type DataStatus = "available" | "partial" | "unavailable";

/**
 * The schema of a `Figure` of `value`: the value only when it is known, the cause and the unlock
 * when not.
 */
export function figureSchema<S extends z.ZodType>(value: S) {
  return z.discriminatedUnion("status", [
    z.object({
      status: z.literal("available"),
      value,
      reason: z.null(),
      unlockedBy: z.null(),
      docsPath: z.null(),
    }),
    z.object({
      status: z.literal("partial"),
      value,
      reason: z.string(),
      unlockedBy: z.string().nullable(),
      docsPath: z.string().nullable(),
    }),
    z.object({
      status: z.literal("unavailable"),
      value: z.null(),
      reason: z.string(),
      /** Null when nothing unlocks it (e.g. no live chunks yet): the figure is empty, not missing. */
      unlockedBy: z.string().nullable(),
      docsPath: z.string().nullable(),
    }),
  ]);
}

/** A figure of a data view: the value only when it is known, the cause and the unlock when not. */
export type Figure<T> = z.infer<ReturnType<typeof figureSchema<z.ZodType<T>>>>;

/** Numerator, denominator and ratio, all computed by the API (no arithmetic in the UI). */
export const ratioSchema = z.object({
  numerator: z.number(),
  denominator: z.number(),
  ratio: z.number(),
});
export type Ratio = z.infer<typeof ratioSchema>;

/** The range the API applied, echoed back. `defaulted` is true when the server chose it. */
const appliedRangeSchema = z.object({
  from: z.string().nullable(),
  to: z.string().nullable(),
  defaulted: z.boolean(),
  label: z.string(),
});
export type AppliedRange = z.infer<typeof appliedRangeSchema>;

/** An `available` figure: the value, no reason. */
export function available<T>(value: T): Figure<T> {
  return {
    status: "available",
    value,
    reason: null,
    unlockedBy: null,
    docsPath: null,
  };
}

/** A `partial` figure: the value, and why it may be off. */
export function partial<T>(
  value: T,
  reason: string,
  unlockedBy: string | null = null,
  docsPath: string | null = null,
): Figure<T> {
  return { status: "partial", value, reason, unlockedBy, docsPath };
}

/** An `unavailable` figure: no value, the reason and what unlocks it. */
export function unavailable<T>(
  reason: string,
  unlockedBy: string | null,
  docsPath: string | null = null,
): Figure<T> {
  return { status: "unavailable", value: null, reason, unlockedBy, docsPath };
}

/** The same figure with its value mapped by `fn` (status, reason and unlock kept). */
export function mapFigure<T, U>(f: Figure<T>, fn: (value: T) => U): Figure<U> {
  switch (f.status) {
    case "available":
      return available(fn(f.value));
    case "partial":
      return partial(fn(f.value), f.reason, f.unlockedBy, f.docsPath);
    case "unavailable":
      return unavailable(f.reason, f.unlockedBy, f.docsPath);
  }
}

/** Numerator over denominator with the ratio; the denominator must be above 0. */
export function ratioOf(numerator: number, denominator: number): Ratio {
  if (denominator <= 0) {
    throw new Error("ratioOf: the denominator must be above 0");
  }
  return { numerator, denominator, ratio: numerator / denominator };
}

/** Guide section of each ingestion signal (the `docsPath` of its unlock). */
export const OBSERVER_DOCS = {
  "index-writes": signalGuidePath("index-writes"),
  "source-reads": signalGuidePath("source-reads"),
} as const;

const unlock = (id: SignalId): string =>
  `${SIGNAL_CATALOG[id].name}: ${SIGNAL_CATALOG[id].unlockedBy}`;
export const RETRIEVAL_IDS_UNLOCK = unlock("retrieval-ids");
export const CONTENT_HASHES_UNLOCK =
  "ctxflow.source_hash on the source reads and on the chunks the ingestion writes (the ctxflow SDK sends both)";

/** Wording of a data view in the catalog; `requires` feeds the "unlocks" of the signals page. */
interface DataViewSpec {
  label: string;
  definition: string;
  requires: readonly SignalId[];
}

export type DataViewId =
  "index-health" | "sources" | "never-retrieved" | "delivered";

/** Catalog of the data views, the twin of `METRIC_CATALOG`. */
export const DATA_VIEW_CATALOG: Record<DataViewId, DataViewSpec> = {
  "index-health": {
    label: "Index health",
    definition:
      "Source coverage of the live chunks, ID stability, adds and deletes per day, lag source to index.",
    requires: ["index-writes"],
  },
  sources: {
    label: "Source freshness",
    definition:
      "Per source: the last version, when it changed, and whether the index has it.",
    requires: ["source-reads"],
  },
  "never-retrieved": {
    label: "Never retrieved",
    definition:
      "Live chunks and documents that no agent retrieved in the range.",
    requires: ["retrieval-ids", "index-writes"],
  },
  delivered: {
    label: "Context delivered",
    definition:
      "Chunks given to the model: the items a retrieval or tool call of the turn returned, counted once per turn. Says what the model was handed, not what it did with it.",
    requires: ["retrieval-ids"],
  },
};

/** Query of the data views: `from` inclusive, `to` exclusive, ISO 8601 (as `metricsQuerySchema`). */
export const dataViewQuerySchema = z
  .object(rangeFields)
  .refine(rangeOrdered, RANGE_ORDER_ISSUE);
export type DataViewQuery = z.infer<typeof dataViewQuerySchema>;

/** `2026-11-17` for a midnight UTC, else `2026-11-17 09:30 UTC`. */
function boundLabel(iso: string): string {
  const d = new Date(iso).toISOString();
  return d.endsWith("T00:00:00.000Z")
    ? d.slice(0, 10)
    : `${d.slice(0, 10)} ${d.slice(11, 16)} UTC`;
}

/** The applied range of a query: the bounds as ISO 8601 and the label the page shows. */
export function appliedRange(
  from: string | null,
  to: string | null,
  defaulted = false,
  label?: string,
): AppliedRange {
  const start = from === null ? "start" : boundLabel(from);
  const end = to === null ? "now" : boundLabel(to);
  const text = from === null && to === null ? "All time" : `${start} to ${end}`;
  return {
    from: from === null ? null : new Date(from).toISOString(),
    to: to === null ? null : new Date(to).toISOString(),
    defaulted,
    label: label ?? text,
  };
}

/** What a signal enables, derived from the three catalogs (one source, nothing written by hand). */
export type { SignalUnlock } from "./capabilities";

/** Metrics, omission kinds and views whose catalog `requires` the signal. */
export function unlocksOf(signal: SignalId): SignalUnlock[] {
  const metrics = Object.entries(METRIC_CATALOG)
    .filter(([, m]) => m.requires.includes(signal))
    .map(([id, m]) => ({ kind: "metric" as const, id, label: m.label }));
  const omissions = Object.entries(OMISSION_CATALOG)
    .filter(([, o]) => o.requires.includes(signal))
    .map(([id, o]) => ({ kind: "omission" as const, id, label: o.label }));
  const views = Object.entries(DATA_VIEW_CATALOG)
    .filter(([, v]) => v.requires.includes(signal))
    .map(([id, v]) => ({ kind: "view" as const, id, label: v.label }));
  return [...metrics, ...omissions, ...views];
}

// ---------------------------------------------------------------------------------------------
// Index health: GET /api/environments/:environmentId/data/index-health?from&to
// ---------------------------------------------------------------------------------------------

/** Declared-source coverage of one index: live chunks with `source_id` and `source_version`, over live chunks. */
const indexCoverageSchema = z.object({
  indexName: z.string(),
  level: z.enum(OBSERVER_LEVELS),
  liveChunks: z.number().int(),
  coverage: figureSchema(ratioSchema),
});
export type IndexCoverage = z.infer<typeof indexCoverageSchema>;

/** `id_mode` of an index event; any other value is `unknown`. */
const idModeSchema = z.enum(["default", "deterministic", "unknown"]);

/** ID stability for one `id_mode`: chunks of re-ingested groups that kept their `chunk_id`. */
const idStabilityRowSchema = z.object({
  idMode: idModeSchema,
  stability: figureSchema(ratioSchema),
});
export type IdStabilityRow = z.infer<typeof idStabilityRowSchema>;

const dailyChangeSchema = z.object({
  /** UTC day, `YYYY-MM-DD`. */
  day: z.string(),
  inserts: z.number().int(),
  updates: z.number().int(),
  deletes: z.number().int(),
  /** `inserts + updates + deletes`, computed by the API. */
  total: z.number().int(),
  /** `resync` baselines: not changes, counted apart. */
  baselines: z.number().int(),
});
export type DailyChange = z.infer<typeof dailyChangeSchema>;

const dailyChangesSchema = z.object({
  /** The range of the series: the query's range, cut to its last days when longer than the cap (`defaulted`). */
  range: appliedRangeSchema,
  /** Changes of the whole series. */
  total: z.number().int(),
  /** Largest `total` of a day, to scale the bars. */
  peak: z.number().int(),
  days: z.array(dailyChangeSchema),
});
export type DailyChanges = z.infer<typeof dailyChangesSchema>;

export const lagStatsSchema = z.object({
  /** Null when no change was measured yet (all are pending). */
  medianSeconds: z.number().nullable(),
  p95Seconds: z.number().nullable(),
  maxS: z.number().nullable(),
  /** Changes whose lag was measured. */
  measured: z.number().int(),
  /** Changes with no matching index event yet, and the age of the oldest. */
  pending: z.object({
    count: z.number().int(),
    oldestAgeS: z.number().nullable(),
  }),
  /** Largest sum of the two polling windows of a measured change: how far a lag can be off. */
  uncertaintyS: z.number(),
});
export type LagStats = z.infer<typeof lagStatsSchema>;

export const indexHealthSchema = z.object({
  environmentId: z.string(),
  /** Instant the "now" figures are computed at (`to`, or the query time). */
  asOf: z.string(),
  range: appliedRangeSchema,
  coverage: z.object({
    indexes: z.array(indexCoverageSchema),
    total: figureSchema(ratioSchema),
  }),
  idStability: figureSchema(z.array(idStabilityRowSchema)),
  daily: figureSchema(dailyChangesSchema),
  lag: figureSchema(lagStatsSchema),
});
export type IndexHealth = z.infer<typeof indexHealthSchema>;

// ---------------------------------------------------------------------------------------------
// Sources: GET /api/environments/:environmentId/data/sources?from&to&cursor&limit
// ---------------------------------------------------------------------------------------------

export const sourcesQuerySchema = dataViewQuerySchema.and(pageQuerySchema);
export type SourcesQuery = z.infer<typeof sourcesQuerySchema>;

const sourceRowSchema = z.object({
  sourceName: z.string(),
  sourceId: z.string(),
  /** Title the instrumentation declared for the document; null when none. */
  sourceTitle: z.string().nullable(),
  /** sha256 at `content-hashes`; ETag or `<mtime_ns>:<size>` at `versions-only`; null when the observer sent none. */
  version: z.string().nullable(),
  /** Facts of the version the observer read (by `version`, else by hash); null when the ingestion never read it. */
  versionFacts: versionFactsSchema.nullable(),
  /** Null at `versions-only`. */
  hash: z.string().nullable(),
  level: z.enum(OBSERVER_LEVELS),
  op: z.enum(["insert", "update", "delete"]),
  /** Last event that is not a `resync`; null when only baselines exist. */
  lastChangedAt: z.string().nullable(),
  /** When the observer first saw the source: the label of a baseline row. */
  firstObservedAt: z.string(),
  /** From the index. */
  liveChunks: figureSchema(z.number()),
  /** The index holds the current `source_hash`; at `versions-only` it is unknown. */
  indexUpToDate: figureSchema(z.boolean()),
  /** Last source event is a delete and live chunks > 0. */
  deletedStillIndexed: figureSchema(z.boolean()),
});
export type SourceRow = z.infer<typeof sourceRowSchema>;

const sourcesTotalsSchema = z.object({
  observed: figureSchema(z.number()),
  changedInRange: figureSchema(z.number()),
  deletedStillIndexed: figureSchema(z.number()),
  indexBehind: figureSchema(z.number()),
});

export const sourceFreshnessSchema = z.object({
  environmentId: z.string(),
  range: appliedRangeSchema,
  /** Order applied: deleted-with-chunks first, index-behind second, then `lastChangedAt` desc. */
  sort: z.literal("deleted_indexed_first"),
  totals: sourcesTotalsSchema,
  items: z.array(sourceRowSchema),
  nextCursor: z.string().nullable(),
});
export type SourceFreshness = z.infer<typeof sourceFreshnessSchema>;

// ---------------------------------------------------------------------------------------------
// Records: GET /api/environments/:environmentId/data/records?from&to&cursor&limit
// ---------------------------------------------------------------------------------------------

export const recordsQuerySchema = dataViewQuerySchema.and(pageQuerySchema);
export type RecordsQuery = z.infer<typeof recordsQuerySchema>;

/** A data source (`ctxflow.data.source`) and the distinct records its tool reads returned. */
const recordSourceRowSchema = z.object({
  dataSource: z.string(),
  /** Distinct records (`item_ref`) read from the source in the range. */
  records: z.number().int(),
  /** Distinct records a `data.write` wrote in the range, also when nothing read them. */
  written: z.number().int(),
});

/** Response of `GET .../data/records`: the records read in the range, by data source. */
export const recordsReadSchema = z.object({
  environmentId: z.string(),
  range: appliedRangeSchema,
  /** Most records first, then the source name. */
  items: z.array(recordSourceRowSchema),
  nextCursor: z.string().nullable(),
});
export type RecordsRead = z.infer<typeof recordsReadSchema>;

/**
 * Query of `GET .../data/record-versions`: the records of the window one by one. `from` and `to`
 * are required, at most 30 days apart; `source` keeps one data source.
 */
export const recordVersionsQuerySchema = z
  .object({
    ...windowFields,
    source: z.string().min(1).max(4096).optional(),
  })
  .and(pageQuerySchema)
  .superRefine(checkWindow);
export type RecordVersionsQuery = z.infer<typeof recordVersionsQuerySchema>;

/** One record: when it was last read and its last written version, who wrote it and when. */
const recordVersionRowSchema = z.object({
  /** `<source>/<id>`. */
  sourceId: z.string(),
  /** The declared data source and the record id, as stored: either may hold a `/`. */
  source: z.string(),
  id: z.string(),
  /** ISO 8601 of the latest turn that read it in the window; null when it was only written. */
  lastReadAt: z.string().nullable(),
  reads: z.number().int(),
  /** Version of the latest write in the window; null when none, or when the write named no version. */
  lastWrittenVersion: z.string().nullable(),
  /** ISO 8601 `observed_at` of the latest write; null when it was never written in the window. */
  lastWrittenAt: z.string().nullable(),
  /** The writer, `service.name` of the `data.write` span: also an ETL job outside any turn. */
  writer: z.string().nullable(),
  writes: z.number().int(),
});

export const recordVersionsPageSchema = z.object({
  window: appliedWindowSchema,
  /** Latest activity (read or write) first, then the source id. */
  items: z.array(recordVersionRowSchema),
  nextCursor: z.string().nullable(),
});
export type RecordVersionsPage = z.infer<typeof recordVersionsPageSchema>;

// ---------------------------------------------------------------------------------------------
// never-retrieved: `GET /api/environments/:environmentId/data/never-retrieved`
// ---------------------------------------------------------------------------------------------

const NEVER_RETRIEVED_LEVELS = ["documents", "chunks"] as const;
export type NeverRetrievedLevel = (typeof NEVER_RETRIEVED_LEVELS)[number];

/** Query of `GET .../data/never-retrieved`: `from` inclusive, `to` exclusive, keyset pagination. */
export const neverRetrievedQuerySchema = pageQuerySchema
  .extend({
    ...rangeFields,
    level: z.enum(NEVER_RETRIEVED_LEVELS).default("documents"),
  })
  .refine(rangeOrdered, RANGE_ORDER_ISSUE);
export type NeverRetrievedQuery = z.infer<typeof neverRetrievedQuerySchema>;

/** The guard against a false 0: do the retrieved ids exist in the index? Null: nothing to measure. */
const matchGuardSchema = z.object({
  /** Distinct retrieved `item_ref`s in the range that are chunk ids of the index, over all of them. Null when nothing was retrieved. */
  matchRate: ratioSchema.nullable(),
  /**
   * Retrieval id coverage of the newest retrieval calls of the environment, NOT of the range: retrievals with ids, over retrievals.
   * Null when it has no denominator.
   */
  retrievalIdCoverage: ratioSchema.nullable(),
  /** Both rates are 100 % (or null): the list is exact. The figure is `partial` otherwise. */
  complete: z.boolean(),
});
export type MatchGuard = z.infer<typeof matchGuardSchema>;

/**
 * A document (`source_id`, across the indexes of the environment) with live chunks nobody retrieved. A document that a
 * retrieved item declares by `source_id` is retrieved and is not listed.
 */
const neverDocumentRowSchema = z.object({
  /** Null is the "unknown source" row: live chunks that declare no `source_id`. */
  sourceId: z.string().nullable(),
  /** Title the instrumentation declared for the document; null when none. */
  sourceTitle: z.string().nullable(),
  /** Indexes the document has live chunks in; its counts add them up. */
  indexCount: z.number().int(),
  liveChunks: z.number().int(),
  neverRetrievedChunks: z.number().int(),
  /** Every live chunk of the document was never retrieved (`neverRetrievedChunks` = `liveChunks`). */
  fullyNeverRetrieved: z.boolean(),
  /** Oldest "in the index since" of its chunks (first event seen). */
  inIndexSince: z.string(),
});
export type NeverDocumentRow = z.infer<typeof neverDocumentRowSchema>;

const neverChunkRowSchema = z.object({
  chunkId: z.string(),
  indexName: z.string(),
  sourceId: z.string().nullable(),
  /** Title the instrumentation declared for the chunk's document; null when none. */
  sourceTitle: z.string().nullable(),
  version: z.string().nullable(),
  inIndexSince: z.string(),
});
export type NeverChunkRow = z.infer<typeof neverChunkRowSchema>;

const neverRetrievedItemsSchema = z.discriminatedUnion("level", [
  z.object({
    level: z.literal("documents"),
    items: z.array(neverDocumentRowSchema),
    nextCursor: z.string().nullable(),
  }),
  z.object({
    level: z.literal("chunks"),
    items: z.array(neverChunkRowSchema),
    nextCursor: z.string().nullable(),
  }),
]);
export type NeverRetrievedItems = z.infer<typeof neverRetrievedItemsSchema>;

const neverRetrievedContentSchema = z.object({
  guard: matchGuardSchema,
  /** Never retrieved live chunks over live chunks in the range. */
  total: ratioSchema,
  page: neverRetrievedItemsSchema,
});
export type NeverRetrievedContent = z.infer<typeof neverRetrievedContentSchema>;

/** Response of `GET .../data/never-retrieved`. */
export const neverRetrievedSchema = z.object({
  environmentId: z.string(),
  range: appliedRangeSchema,
  result: figureSchema(neverRetrievedContentSchema),
});
export type NeverRetrieved = z.infer<typeof neverRetrievedSchema>;

// ---------------------------------------------------------------------------------------------
// delivered: `GET /api/environments/:environmentId/data/delivered`
// ---------------------------------------------------------------------------------------------

/** Turns that were delivered a number of chunks in the range `label` (`0`, `1`, `2-3`, `4-6`, `7+`). */
const deliveredBucketSchema = z.object({
  label: z.string(),
  turns: z.number().int(),
});

/** A document (declared `source_id`) and how many times its chunks were delivered. */
const deliveredDocumentSchema = z.object({
  sourceId: z.string(),
  /** Title the instrumentation declared for the document; null when none. */
  sourceTitle: z.string().nullable(),
  /** Distinct (turn, chunk) pairs of the document. */
  delivered: z.number().int(),
  /** Distinct turns that were delivered one of its chunks. */
  turns: z.number().int(),
});

/** Most documents {@link DeliveredContent.topDocuments} lists. */
export const DELIVERED_TOP_DOCUMENTS = 5;

const deliveredContentSchema = z.object({
  /** Items delivered in the range (chunks and records; the field keeps its name `chunks`): distinct (turn, item) pairs. */
  chunks: z.number().int(),
  /** Turns in the range, with or without delivered chunks. */
  turns: z.number().int(),
  /** Items over turns; null when the range has no turn. */
  perTurn: z.number().nullable(),
  /** Turns by chunks delivered, in bucket order; the buckets add up to `turns`. */
  distribution: z.array(deliveredBucketSchema),
  /** Documents with most chunks delivered, at most {@link DELIVERED_TOP_DOCUMENTS}; chunks with no `source_id` are not listed. */
  topDocuments: z.array(deliveredDocumentSchema),
});
export type DeliveredContent = z.infer<typeof deliveredContentSchema>;

/** Response of `GET .../data/delivered`. */
export const deliveredSchema = z.object({
  environmentId: z.string(),
  range: appliedRangeSchema,
  result: figureSchema(deliveredContentSchema),
});
export type Delivered = z.infer<typeof deliveredSchema>;

// ---------------------------------------------------------------------------------------------
// App calls: GET /api/environments/:environmentId/data/app-calls
// ---------------------------------------------------------------------------------------------

/** Groups listed per response, most calls first. */
export const MAX_APP_CALL_GROUPS = 200;

/** Query of the groups: `from` and `to` are required, at most 30 days apart. */
export const appCallsQuerySchema = z
  .object({
    ...windowFields,
    /** Groups to skip, most calls first: the next page starts at `nextOffset`. */
    offset: z.coerce.number().int().min(0).max(1_000_000).default(0),
  })
  .superRefine(checkWindow);
export type AppCallsQuery = z.infer<typeof appCallsQuerySchema>;

/** One group of app traffic: the calls of traces with no turn, by service, protocol, host and template. */
const appCallGroupSchema = z.object({
  /** `service.name` of the calling app; null when the span said none. */
  serviceName: z.string().nullable(),
  protocol: z.enum(["http", "db", "mcp"]),
  /** HTTP host, database server address or MCP server; null when unknown. */
  host: z.string().nullable(),
  /** Route template, table or MCP resource; null when the call named none. */
  targetTemplate: z.string().nullable(),
  /**
   * Set when the group is transport that no call of the lists carries: `model` for the HTTP
   * of a model call, `mcp` for the JSON-RPC of an MCP call. Transport of a listed call is folded
   * under it and counted nowhere else; this group keeps the rest visible.
   */
  transport: z.enum(["model", "mcp"]).nullable(),
  /** The template was guessed from the path: the UI marks it. */
  templateDerived: z.boolean(),
  calls: z.number().int(),
  /** Null for a transport group: transport is no call of the app and is in no read or write count. */
  reads: z.number().int().nullable(),
  writes: z.number().int().nullable(),
  unknown: z.number().int().nullable(),
  errors: z.number().int(),
  medianMs: z.number().nullable(),
  p95Ms: z.number().nullable(),
  /** ISO 8601 start of the latest call. */
  lastAt: z.string(),
});
export type AppCallGroup = z.infer<typeof appCallGroupSchema>;

export const appCallsPageSchema = z.object({
  window: appliedWindowSchema,
  items: z.array(appCallGroupSchema),
  /** Distinct groups in the window; more than `items` holds when the list was cut. */
  groupCount: z.number().int(),
  /** `offset` of the next page of groups; null on the last one. */
  nextOffset: z.number().int().nullable(),
});
export type AppCallsPage = z.infer<typeof appCallsPageSchema>;

/**
 * Query of `GET .../data/app-calls/calls`: the calls of one group, newest first. The four group
 * keys (with `transport`) are the identity of the group, so an absent one means null (a call with no host).
 */
export const appCallRowsQuerySchema = z
  .object({
    ...windowFields,
    protocol: z.enum(["http", "db", "mcp"]),
    serviceName: z.string().max(4096).optional(),
    host: z.string().max(4096).optional(),
    targetTemplate: z.string().max(4096).optional(),
    /** The `transport` of the group; absent for a group of calls. */
    transport: z.enum(["model", "mcp"]).optional(),
  })
  .and(pageQuerySchema)
  .superRefine(checkWindow);
export type AppCallRowsQuery = z.infer<typeof appCallRowsQuerySchema>;

/** One call of a group, with the service that made it and its trace. */
const appCallRowSchema = operationViewSchema.extend({
  serviceName: z.string().nullable(),
  traceId: z.string(),
});
export type AppCallRow = z.infer<typeof appCallRowSchema>;

export const appCallRowsPageSchema = z.object({
  window: appliedWindowSchema,
  items: z.array(appCallRowSchema),
  nextCursor: z.string().nullable(),
});
export type AppCallRowsPage = z.infer<typeof appCallRowsPageSchema>;
