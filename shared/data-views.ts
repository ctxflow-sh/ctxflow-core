/**
 * The "data side" views of an environment: the shapes of their endpoints, for the web app and the
 * tests. Sections: base (figures, range, catalog), index health, sources.
 * Every figure is a `Figure<T>` with a `status`: a missing signal is `unavailable` with
 * `value: null`, never 0. Ratios are computed by the API (no arithmetic in the UI).
 */
import { z } from "zod";

import { OBSERVER_LEVELS, versionFactsSchema } from "./lineage";
import { SIGNAL_CATALOG, type SignalId } from "./capabilities";

import { appliedWindowSchema } from "./call-operations";

// ---------------------------------------------------------------------------------------------
// Base
// ---------------------------------------------------------------------------------------------

export type DataStatus = "available" | "partial" | "unavailable";

/**
 * The schema of a `Figure` of `value`: the value only when it is known, the cause and the unlock
 * when not.
 */
function figureSchema<S extends z.ZodType>(value: S) {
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

/** Numerator, denominator and ratio, all computed by the API (no arithmetic in the UI). */
const ratioSchema = z.object({
  numerator: z.number(),
  denominator: z.number(),
  ratio: z.number(),
});

/** The range the API applied, echoed back. `defaulted` is true when the server chose it. */
const appliedRangeSchema = z.object({
  from: z.string().nullable(),
  to: z.string().nullable(),
  defaulted: z.boolean(),
  label: z.string(),
});

const unlock = (id: SignalId): string =>
  `${SIGNAL_CATALOG[id].name}: ${SIGNAL_CATALOG[id].unlockedBy}`;
export const RETRIEVAL_IDS_UNLOCK = unlock("retrieval-ids");

/** What a signal enables, derived from the three catalogs (one source, nothing written by hand). */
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

/** `id_mode` of an index event; any other value is `unknown`. */
const idModeSchema = z.enum(["default", "deterministic", "unknown"]);

/** ID stability for one `id_mode`: chunks of re-ingested groups that kept their `chunk_id`. */
const idStabilityRowSchema = z.object({
  idMode: idModeSchema,
  stability: figureSchema(ratioSchema),
});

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

const dailyChangesSchema = z.object({
  /** The range of the series: the query's range, cut to its last days when longer than the cap (`defaulted`). */
  range: appliedRangeSchema,
  /** Changes of the whole series. */
  total: z.number().int(),
  /** Largest `total` of a day, to scale the bars. */
  peak: z.number().int(),
  days: z.array(dailyChangeSchema),
});

const lagStatsSchema = z.object({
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

const neverRetrievedContentSchema = z.object({
  guard: matchGuardSchema,
  /** Never retrieved live chunks over live chunks in the range. */
  total: ratioSchema,
  page: neverRetrievedItemsSchema,
});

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

/** Response of `GET .../data/delivered`. */
export const deliveredSchema = z.object({
  environmentId: z.string(),
  range: appliedRangeSchema,
  result: figureSchema(deliveredContentSchema),
});
