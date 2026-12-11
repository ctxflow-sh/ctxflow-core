/**
 * The "data side" views of an environment (M13): the contract of their endpoints, one definition
 * for the server and the web. Sections: base (figures, range, catalog), index health, sources.
 * Every figure is a `Figure<T>` with a `status`: a missing signal is `unavailable` with
 * `value: null`, never 0. Ratios are computed by the API (no arithmetic in the UI).
 */
import { z } from "zod";
import { pageQuerySchema } from "./agent-read";
import type { VersionFacts } from "./lineage";
import { signalGuidePath } from "./docs";
import { SIGNAL_CATALOG, type SignalId } from "./capabilities";
import {
  METRIC_CATALOG,
  RANGE_ORDER_ISSUE,
  rangeFields,
  rangeOrdered,
} from "./metrics";
import { OMISSION_CATALOG } from "./omissions";
import {
  checkWindow,
  windowFields,
  type AppliedWindow,
  type OperationView,
} from "./call-operations";

// ---------------------------------------------------------------------------------------------
// Base
// ---------------------------------------------------------------------------------------------

export type DataStatus = "available" | "partial" | "unavailable";

/** A figure of a data view: the value only when it is known, the cause and the unlock when not. */
export type Figure<T> =
  | {
      status: "available";
      value: T;
      reason: null;
      unlockedBy: null;
      docsPath: null;
    }
  | {
      status: "partial";
      value: T;
      reason: string;
      unlockedBy: string | null;
      docsPath: string | null;
    }
  | {
      status: "unavailable";
      value: null;
      reason: string;
      /** Null when nothing unlocks it (e.g. no live chunks yet): the figure is empty, not missing. */
      unlockedBy: string | null;
      docsPath: string | null;
    };

/** Numerator, denominator and ratio, all computed by the API (no arithmetic in the UI). */
export interface Ratio {
  numerator: number;
  denominator: number;
  ratio: number;
}

/** The range the API applied, echoed back. `defaulted` is true when the server chose it. */
export interface AppliedRange {
  from: string | null;
  to: string | null;
  defaulted: boolean;
  label: string;
}

/** Level of an observer: N1 sees versions only, N2 also sees content hashes. */
type ObserverLevel = "N1" | "N2";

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
  S9: signalGuidePath("S9"),
  S10: signalGuidePath("S10"),
} as const;

const unlock = (id: SignalId): string =>
  `${id} ${SIGNAL_CATALOG[id].name}: ${SIGNAL_CATALOG[id].unlockedBy}`;
export const S4_UNLOCK = unlock("S4");
export const N2_UNLOCK =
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
    requires: ["S9"],
  },
  sources: {
    label: "Source freshness",
    definition:
      "Per source: the last version, when it changed, and whether the index has it.",
    requires: ["S10"],
  },
  "never-retrieved": {
    label: "Never retrieved",
    definition:
      "Live chunks and documents that no agent retrieved in the range.",
    requires: ["S4", "S9"],
  },
  delivered: {
    label: "Context delivered",
    definition:
      "Chunks given to the model: the items a retrieval or tool call of the turn returned, counted once per turn. Says what the model was handed, not what it did with it.",
    requires: ["S4"],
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
export interface SignalUnlock {
  kind: "metric" | "omission" | "view";
  id: string;
  label: string;
}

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

/** C1 coverage of one index: live chunks with `source_id` and `source_version`, over live chunks. */
export interface IndexCoverage {
  indexName: string;
  level: ObserverLevel;
  liveChunks: number;
  coverage: Figure<Ratio>;
}

/** `id_mode` of an index event; any other value is `unknown`. */
export type IdMode = "default" | "deterministic" | "unknown";

/** M2 for one `id_mode`: chunks of re-ingested groups that kept their `chunk_id`. */
export interface IdStabilityRow {
  idMode: IdMode;
  stability: Figure<Ratio>;
}

export interface DailyChange {
  /** UTC day, `YYYY-MM-DD`. */
  day: string;
  inserts: number;
  updates: number;
  deletes: number;
  /** `inserts + updates + deletes`, computed by the API. */
  total: number;
  /** `resync` baselines: not changes, counted apart. */
  baselines: number;
}

export interface DailyChanges {
  /** The range of the series: the last 30 days when the query has none (`defaulted`). */
  range: AppliedRange;
  /** Changes of the whole series. */
  total: number;
  /** Largest `total` of a day, to scale the bars. */
  peak: number;
  days: DailyChange[];
}

export interface LagStats {
  /** Null when no change was measured yet (all are pending). */
  medianS: number | null;
  p95S: number | null;
  maxS: number | null;
  /** Changes whose lag was measured. */
  measured: number;
  /** Changes with no matching index event yet, and the age of the oldest. */
  pending: { count: number; oldestAgeS: number | null };
  /** Largest sum of the two polling windows of a measured change: how far a lag can be off. */
  uncertaintyS: number;
}

export interface IndexHealth {
  environmentId: string;
  /** Instant the "now" figures are computed at (`to`, or the query time). */
  asOf: string;
  range: AppliedRange;
  coverage: { indexes: IndexCoverage[]; total: Figure<Ratio> };
  idStability: Figure<IdStabilityRow[]>;
  daily: Figure<DailyChanges>;
  lag: Figure<LagStats>;
}

// ---------------------------------------------------------------------------------------------
// Sources: GET /api/environments/:environmentId/data/sources?from&to&cursor&limit
// ---------------------------------------------------------------------------------------------

export const sourcesQuerySchema = dataViewQuerySchema.and(pageQuerySchema);
export type SourcesQuery = z.infer<typeof sourcesQuerySchema>;

export interface SourceRow {
  sourceName: string;
  sourceId: string;
  /** Title the instrumentation declared for the document; null when none. */
  sourceTitle: string | null;
  /** sha256 at N2; ETag or `<mtime_ns>:<size>` at N1; null when the observer sent none. */
  version: string | null;
  /** Facts of the version the observer read (by `version`, else by hash); null when the ingestion never read it. */
  versionFacts: VersionFacts | null;
  /** Null at N1. */
  hash: string | null;
  level: ObserverLevel;
  op: "insert" | "update" | "delete";
  /** Last event that is not a `resync`; null when only baselines exist. */
  lastChangedAt: string | null;
  /** When the observer first saw the source: the label of a baseline row. */
  firstObservedAt: string;
  /** From the index (S9). */
  liveChunks: Figure<number>;
  /** The index holds the current `source_hash`; at N1 it is unknown. */
  indexUpToDate: Figure<boolean>;
  /** Last source event is a delete and live chunks > 0. */
  deletedStillIndexed: Figure<boolean>;
}

export interface SourcesTotals {
  observed: Figure<number>;
  changedInRange: Figure<number>;
  deletedStillIndexed: Figure<number>;
  indexBehind: Figure<number>;
}

export interface SourceFreshness {
  environmentId: string;
  range: AppliedRange;
  /** Order applied: deleted-with-chunks first, index-behind second, then `lastChangedAt` desc. */
  sort: "deleted_indexed_first";
  totals: SourcesTotals;
  items: SourceRow[];
  nextCursor: string | null;
}

// ---------------------------------------------------------------------------------------------
// Records: GET /api/environments/:environmentId/data/records?from&to&cursor&limit (6-1)
// ---------------------------------------------------------------------------------------------

export const recordsQuerySchema = dataViewQuerySchema.and(pageQuerySchema);
export type RecordsQuery = z.infer<typeof recordsQuerySchema>;

/** A data source (C7 `ctxflow.data.source`) and the distinct records its tool reads returned. */
interface RecordSourceRow {
  dataSource: string;
  /** Distinct records (`item_ref`) read from the source in the range. */
  records: number;
  /** Distinct records a `data.write` wrote in the range, also when nothing read them (6-2, AC8). */
  written: number;
}

/** Response of `GET .../data/records`: the records read in the range, by data source. */
export interface RecordsRead {
  environmentId: string;
  range: AppliedRange;
  /** Most records first, then the source name. */
  items: RecordSourceRow[];
  nextCursor: string | null;
}

/**
 * Query of `GET .../data/record-versions`: the records of the window one by one. `from` and `to`
 * are required, at most 30 days apart (D18); `source` keeps one data source.
 */
export const recordVersionsQuerySchema = z
  .object({
    ...windowFields,
    source: z.string().min(1).max(4096).optional(),
  })
  .and(pageQuerySchema)
  .superRefine(checkWindow);
export type RecordVersionsQuery = z.infer<typeof recordVersionsQuerySchema>;

/** One record: when it was last read and its last written version, who wrote it and when (6-2, D7). */
interface RecordVersionRow {
  /** `<source>/<id>`. */
  sourceId: string;
  /** The declared data source and the record id, as stored: either may hold a `/`. */
  source: string;
  id: string;
  /** ISO 8601 of the latest turn that read it in the window; null when it was only written. */
  lastReadAt: string | null;
  reads: number;
  /** Version of the latest write in the window; null when none, or when the write named no version. */
  lastWrittenVersion: string | null;
  /** ISO 8601 `observed_at` of the latest write; null when it was never written in the window. */
  lastWrittenAt: string | null;
  /** The writer, `service.name` of the `data.write` span: also an ETL job outside any turn. */
  writer: string | null;
  writes: number;
}

export interface RecordVersionsPage {
  window: AppliedWindow;
  /** Latest activity (read or write) first, then the source id. */
  items: RecordVersionRow[];
  nextCursor: string | null;
}

// ---------------------------------------------------------------------------------------------
// never-retrieved: `GET /api/environments/:environmentId/data/never-retrieved` (M13 T3)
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
export interface MatchGuard {
  /** Distinct retrieved `item_ref`s in the range that are chunk ids of the index, over all of them. Null when nothing was retrieved. */
  matchRate: Ratio | null;
  /**
   * S4 coverage of the newest retrieval calls of the environment, NOT of the range: retrievals with ids, over retrievals.
   * Null when it has no denominator.
   */
  s4Coverage: Ratio | null;
  /** Both rates are 100 % (or null): the list is exact. The figure is `partial` otherwise. */
  complete: boolean;
}

/**
 * A document (`source_id`, across the indexes of the environment) with live chunks nobody retrieved. A document that a
 * retrieved item declares by `source_id` is retrieved and is not listed.
 */
export interface NeverDocumentRow {
  /** Null is the "unknown source" row: live chunks that declare no `source_id`. */
  sourceId: string | null;
  /** Title the instrumentation declared for the document; null when none. */
  sourceTitle: string | null;
  /** Indexes the document has live chunks in; its counts add them up. */
  indexCount: number;
  liveChunks: number;
  neverRetrievedChunks: number;
  /** Every live chunk of the document was never retrieved (`neverRetrievedChunks` = `liveChunks`). */
  fullyNeverRetrieved: boolean;
  /** Oldest "in the index since" of its chunks (first event seen). */
  inIndexSince: string;
}

export interface NeverChunkRow {
  chunkId: string;
  indexName: string;
  sourceId: string | null;
  /** Title the instrumentation declared for the chunk's document; null when none. */
  sourceTitle: string | null;
  version: string | null;
  inIndexSince: string;
}

export type NeverRetrievedItems =
  | { level: "documents"; items: NeverDocumentRow[]; nextCursor: string | null }
  | { level: "chunks"; items: NeverChunkRow[]; nextCursor: string | null };

export interface NeverRetrievedContent {
  guard: MatchGuard;
  /** Never retrieved live chunks over live chunks in the range. */
  total: Ratio;
  page: NeverRetrievedItems;
}

/** Response of `GET .../data/never-retrieved`. */
export interface NeverRetrieved {
  environmentId: string;
  range: AppliedRange;
  result: Figure<NeverRetrievedContent>;
}

// ---------------------------------------------------------------------------------------------
// delivered: `GET /api/environments/:environmentId/data/delivered`
// ---------------------------------------------------------------------------------------------

/** Turns that were delivered a number of chunks in the range `label` (`0`, `1`, `2-3`, `4-6`, `7+`). */
interface DeliveredBucket {
  label: string;
  turns: number;
}

/** A document (C1 `source_id`) and how many times its chunks were delivered. */
interface DeliveredDocument {
  sourceId: string;
  /** Title the instrumentation declared for the document; null when none. */
  sourceTitle: string | null;
  /** Distinct (turn, chunk) pairs of the document. */
  delivered: number;
  /** Distinct turns that were delivered one of its chunks. */
  turns: number;
}

/** Most documents {@link DeliveredContent.topDocuments} lists. */
export const DELIVERED_TOP_DOCUMENTS = 5;

export interface DeliveredContent {
  /** Items delivered in the range (chunks and records; the field keeps its name `chunks`): distinct (turn, item) pairs. */
  chunks: number;
  /** Turns in the range, with or without delivered chunks. */
  turns: number;
  /** Items over turns; null when the range has no turn. */
  perTurn: number | null;
  /** Turns by chunks delivered, in bucket order; the buckets add up to `turns`. */
  distribution: DeliveredBucket[];
  /** Documents with most chunks delivered, at most {@link DELIVERED_TOP_DOCUMENTS}; chunks with no `source_id` are not listed. */
  topDocuments: DeliveredDocument[];
}

/** Response of `GET .../data/delivered`. */
export interface Delivered {
  environmentId: string;
  range: AppliedRange;
  result: Figure<DeliveredContent>;
}

// ---------------------------------------------------------------------------------------------
// App calls: GET /api/environments/:environmentId/data/app-calls (6-2 T13)
// ---------------------------------------------------------------------------------------------

/** Groups listed per response, most calls first. */
export const MAX_APP_CALL_GROUPS = 200;

/** Query of the groups: `from` and `to` are required, at most 30 days apart (D18, AC11). */
export const appCallsQuerySchema = z
  .object({
    ...windowFields,
    /** Groups to skip, most calls first: the next page starts at `nextOffset`. */
    offset: z.coerce.number().int().min(0).max(1_000_000).default(0),
  })
  .superRefine(checkWindow);
export type AppCallsQuery = z.infer<typeof appCallsQuerySchema>;

/** One group of app traffic (R4, D11): the calls of traces with no turn, by service, protocol, host and template. */
export interface AppCallGroup {
  /** `service.name` of the calling app; null when the span said none. */
  serviceName: string | null;
  protocol: "http" | "db" | "mcp";
  /** HTTP host, database server address or MCP server; null when unknown. */
  host: string | null;
  /** Route template, table or MCP resource; null when the call named none. */
  targetTemplate: string | null;
  /**
   * Set when the group is transport (R2) that no call of the lists carries: `model` for the HTTP
   * of a model call, `mcp` for the JSON-RPC of an MCP call. Transport of a listed call is folded
   * under it and counted nowhere else; this group keeps the rest visible.
   */
  transport: "model" | "mcp" | null;
  /** The template was guessed from the path (D16): the UI marks it. */
  templateDerived: boolean;
  calls: number;
  /** Null for a transport group: transport is no call of the app and is in no read or write count. */
  reads: number | null;
  writes: number | null;
  unknown: number | null;
  errors: number;
  medianMs: number | null;
  p95Ms: number | null;
  /** ISO 8601 start of the latest call. */
  lastAt: string;
}

export interface AppCallsPage {
  window: AppliedWindow;
  items: AppCallGroup[];
  /** Distinct groups in the window; more than `items` holds when the list was cut. */
  groupCount: number;
  /** `offset` of the next page of groups; null on the last one. */
  nextOffset: number | null;
}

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
export interface AppCallRow extends OperationView {
  serviceName: string | null;
  traceId: string;
}

export interface AppCallRowsPage {
  window: AppliedWindow;
  items: AppCallRow[];
  nextCursor: string | null;
}
