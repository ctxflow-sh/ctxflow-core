import { z } from "zod";
import { isoDateTime } from "./contract/conventions";
import { SIGNAL_CATALOG } from "./capabilities";

/**
 * Lineage of a retrieved context item: was the chunk in the index
 * at the time of the retrieval (chunk validity) and was its source still the published one (source state). Computed at
 * read time from the observer events; every verdict that is not certain says so with a reason,
 * and `unknown` / `ambiguous` are never counted as current or stale. Contract-first: the reader
 * (`server/analytics/lineage.repo.ts`) returns these codes and the API returns this shape.
 */

/** Validity of the chunk in the index at t. */
const chunkValiditySchema = z.enum([
  "valid",
  "not_valid",
  "unknown",
  "ambiguous",
]);

/** State of the source of the item at t (`SourceState` of the semconv registry). */
const sourceStateSchema = z.enum(["current", "stale", "unknown", "ambiguous"]);
export type SourceState = z.infer<typeof sourceStateSchema>;

/** Why the chunk validity is what it is (`validityReasonCode`). */
const chunkValidityReasonCodeSchema = z.enum([
  "in_interval",
  "deleted_before_t",
  "not_indexed_yet",
  "never_observed",
  "no_index_signal",
  "not_a_chunk",
  "no_retrieval_time",
  "within_poll_window",
  "resync_gap",
  "multiple_indexes",
  "not_verifiable",
  "content_mismatch",
  "hash_ambiguous",
]);
export type ChunkValidityReasonCode = z.infer<
  typeof chunkValidityReasonCodeSchema
>;

/** Why the source state is what it is (`sourceReasonCode`). */
const sourceStateReasonCodeSchema = z.enum([
  "source_deleted",
  "chunk_deleted",
  "hash_mismatch",
  "hash_match",
  "version_mismatch",
  "version_match",
  "not_verifiable",
  "content_mismatch",
  "hash_ambiguous",
  "within_poll_window",
  "resync_gap",
  "multiple_sources",
  "multiple_indexes",
  "no_source_id",
  "no_item_hash",
  "source_not_observed",
  "source_level_versions_only",
  "no_published_hash",
  "no_source_signal",
  "no_retrieval_time",
]);
export type SourceStateReasonCode = z.infer<typeof sourceStateReasonCodeSchema>;

/** The state each source state reason implies; a pair outside this table is a bug. */
export const SOURCE_REASON_STATE: Record<SourceStateReasonCode, SourceState> = {
  source_deleted: "stale",
  chunk_deleted: "stale",
  hash_mismatch: "stale",
  hash_match: "current",
  version_mismatch: "stale",
  version_match: "current",
  not_verifiable: "unknown",
  content_mismatch: "ambiguous",
  hash_ambiguous: "ambiguous",
  within_poll_window: "ambiguous",
  resync_gap: "ambiguous",
  multiple_sources: "ambiguous",
  multiple_indexes: "ambiguous",
  no_source_id: "unknown",
  no_item_hash: "unknown",
  source_not_observed: "unknown",
  source_level_versions_only: "unknown",
  no_published_hash: "unknown",
  no_source_signal: "unknown",
  no_retrieval_time: "unknown",
};

/** One sentence per reason code, in the words the UI and the omissions show. */
export const LINEAGE_REASON_TEXT: Record<
  ChunkValidityReasonCode | SourceStateReasonCode,
  string
> = {
  in_interval: "The chunk was in the index when it was retrieved",
  deleted_before_t:
    "The chunk had been deleted from the index when it was retrieved",
  not_indexed_yet: "The chunk was not in the index yet when it was retrieved",
  never_observed: "No write of this chunk was seen before the retrieval",
  no_index_signal: "The environment has no index events",
  not_a_chunk: "The item is not a chunk, so it has no index entry",
  no_retrieval_time: "The retrieval has no start time",
  within_poll_window:
    "The retrieval happened inside the uncertainty window of the change: it may have come before or after",
  resync_gap:
    "The retrieval falls in the gap that a resync baseline closes, and the baseline changes the state",
  multiple_indexes:
    "Two indexes disagree about the chunk, or about its source hash, at that time",
  source_deleted: "The source was deleted when the chunk was retrieved",
  chunk_deleted:
    "The chunk had been deleted from the index when it was retrieved",
  hash_mismatch:
    "The hash of the chunk differs from the source hash published at that time",
  hash_match:
    "The hash of the chunk equals the source hash published at that time",
  version_mismatch:
    "The pipeline had already read another version of the source than the chunk's when it was retrieved",
  version_match:
    "The version of the chunk was the one the pipeline had read from the source when it was retrieved",
  not_verifiable:
    "The item cannot be checked against the index: it has neither an id nor a text. It counts as neither up to date nor stale",
  hash_ambiguous:
    "The item has no known id and its text hash matches two or more chunks written to the index: it cannot be tied to one",
  content_mismatch:
    "The text the store returned is not the text the pipeline wrote under that id: neither current nor stale",
  multiple_sources:
    "Two sources publish the same source id with different hashes at that time",
  no_source_id: "The item does not declare ctxflow.source_id",
  no_item_hash:
    "Neither the span nor the index interval gives ctxflow.source_hash for the item",
  source_not_observed: "No read of the source was seen before the retrieval",
  source_level_versions_only:
    "The source read carries a version but no hash of the original",
  no_published_hash: "The source read carries no source hash to compare",
  no_source_signal: "The environment has no source reads",
};

/** What the reader can do to turn an `unknown` verdict into a known one, by reason code. */
export const LINEAGE_UNLOCKED_BY: Partial<
  Record<ChunkValidityReasonCode | SourceStateReasonCode, string>
> = {
  no_index_signal: `${SIGNAL_CATALOG["index-writes"].name}: ${SIGNAL_CATALOG["index-writes"].unlockedBy}`,
  no_source_signal: `${SIGNAL_CATALOG["source-reads"].name}: ${SIGNAL_CATALOG["source-reads"].unlockedBy}`,
  never_observed:
    "Ingestion with ctxflow-otel (index writes) running when the chunk was written: only chunks written after it started can be judged",
  no_retrieval_time: "A start time on the tool call or turn span",
  no_source_id: "ctxflow.source_id in document.metadata of the retriever spans",
  no_item_hash:
    "ctxflow.source_hash and ctxflow.source_version in document.metadata of the retriever spans (the ingestion writes them with ctxflow-otel)",
  source_not_observed:
    "Ingestion with ctxflow-otel (source reads) that read the source before the retrieval: only retrievals after its first read can be judged",
  source_level_versions_only:
    "ctxflow.source_hash on the source reads of the ingestion (the ctxflow SDK sends it)",
  no_published_hash:
    "ctxflow.source_hash on the source reads of the ingestion, or an explicit source version (CTXFLOW_SOURCE_VERSION)",
};

/** Who decided: `span` = the hash the agent saw, `index` = the declared source of the index interval. */
const hashOriginSchema = z.enum(["span", "index"]);

/** `verified`: the declared source of the span equals the one of the index interval; `unresolved`: unknown. */
const lineageConfidenceSchema = z.enum(["verified", "observed", "unresolved"]);

/** Level of an observer event: `versions-only` (no hash of the original) or `content-hashes`. */
export const OBSERVER_LEVELS = ["versions-only", "content-hashes"] as const;
const observerLevelSchema = z.enum(OBSERVER_LEVELS);
export type ObserverLevel = z.infer<typeof observerLevelSchema>;

/**
 * Facts of one version of a source, the input of the version name (`displayName`, kind `version`).
 * Computed at read time from event times only. `value` is the declared version; null when the
 * version is told apart by its hash only (the hash itself is not exposed). `versionOrdinal` is the
 * 1-based position in the series of the source in the environment: the versions the ingestion
 * read, ordered by first `observed_at` (not the client's version). `firstSeenAt` is ISO 8601,
 * null when no event that saw it has a time.
 */
export const versionFactsSchema = z.object({
  value: z.string().nullable(),
  versionOrdinal: z.number().int(),
  firstSeenAt: isoDateTime.nullable(),
});
export type VersionFacts = z.infer<typeof versionFactsSchema>;

/**
 * State of the source of an item NOW: its newest observer event, whatever the retrieval time. It
 * is context, not a verdict: the source state stays decided at t (`ItemLineage.sourceState`). The newest event
 * is taken across every source observer that names the source id (the verdict combines them too);
 * when two observers disagree, `latest` is simply the most recent observation, not a reconciliation.
 * Null without a source observer in the environment.
 */
const latestSourceSchema = z.object({
  /** Version of the source now; null when the observer sees none, or when it was deleted. */
  version: z.string().nullable(),
  /** Facts of `version` (or of the hash when the source declares no versions); null when not computable. */
  versionFacts: versionFactsSchema.nullable(),
  /** Source hash now (level `content-hashes`); null at `versions-only`, or when it was deleted. */
  hash: z.string().nullable(),
  /** When the source observer saw this state (ISO 8601). */
  observedAt: isoDateTime,
  /** The newest event is a deletion; `version` and `hash` are then null. */
  deleted: z.boolean(),
  level: observerLevelSchema,
});
export type LatestSource = z.infer<typeof latestSourceSchema>;

/**
 * Lineage of one retrieved context item (`ContextItemView.lineage`): the state of the chunk in
 * the index (chunk validity) and of its source (source state) at the time of the retrieval, each with a reason. An
 * `unknown` verdict carries the integration that unlocks it, never a default value.
 */
export const itemLineageSchema = z.object({
  /** Instant of the retrieval: the tool call start, else the turn start; null when neither exists. */
  t: isoDateTime.nullable(),
  tOrigin: z.enum(["tool_call", "turn"]).nullable(),
  validity: chunkValiditySchema,
  validityReasonCode: chunkValidityReasonCodeSchema,
  validityReason: z.string(),
  /** Set when `validity` is `unknown` and an integration unlocks it. */
  validityUnlockedBy: z.string().nullable(),
  sourceState: sourceStateSchema,
  sourceReasonCode: sourceStateReasonCodeSchema,
  sourceReason: z.string(),
  /** Set when `sourceState` is `unknown` and an integration unlocks it. */
  sourceUnlockedBy: z.string().nullable(),
  /** Source hash, version and level published at t by the source that decides (null when none). */
  published: z.object({
    sourceName: z.string().nullable(),
    hash: z.string().nullable(),
    version: z.string().nullable(),
    /** Facts of that version (by version, else hash) in the series of its source; null when not in it. */
    versionFacts: versionFactsSchema.nullable(),
    level: observerLevelSchema.nullable(),
  }),
  hashOrigin: hashOriginSchema.nullable(),
  /**
   * The server looked the versions of this item up in the series of its source (it knew the
   * source). False: no lookup happened, so a null `versionFacts` (here, on `published`, on `latest`
   * and on the item's own `version`) says nothing about the ingestion.
   */
  versionsLookedUp: z.boolean(),
  /** Source state now, read at query time; null = the source was never observed or has no id. */
  latest: latestSourceSchema.nullable(),
  confidence: lineageConfidenceSchema,
  /** Observer events and ledger evidence that decide (the `evidence_event.seq` of each span event). */
  indexNames: z.array(z.string()),
  indexEventIds: z.array(z.number()),
  sourceEventIds: z.array(z.number()),
  evidenceIds: z.array(z.number()),
});
export type ItemLineage = z.infer<typeof itemLineageSchema>;

/**
 * How much of the stale context is known in a slice, apart from the rate: the rate counts
 * `current` and `stale` only, so the reader needs this to know what it leaves out.
 */
export const staleContextCoverageSchema = z.object({
  /** Retrieved items in the slice, one per (turn, item_ref). */
  total: z.number().int(),
  /** Items whose state is `current` or `stale`. */
  known: z.number().int(),
  /** Items in doubt (poll window, resync gap, several sources or indexes). */
  ambiguous: z.number().int(),
  /** Items with no state, by reason, most frequent first. */
  unknown: z.array(
    z.object({
      reasonCode: sourceStateReasonCodeSchema,
      reason: z.string(),
      count: z.number().int(),
      unlockedBy: z.string().nullable(),
    }),
  ),
  /** Known items by the level of the source observation that decided. */
  knownByLevel: z.object({
    versionsOnly: z.number().int(),
    contentHashes: z.number().int(),
  }),
  /** Sources with at least one known item, over the sources the retrieved items name. */
  sources: z.object({ known: z.number().int(), retrieved: z.number().int() }),
  /** True when the slice held more items than the read evaluates: the newest ones are counted, the older ones are not. */
  truncated: z.boolean(),
});
export type StaleContextCoverage = z.infer<typeof staleContextCoverageSchema>;

/** Why stale context cannot be shown (no known item) and what unlocks it; null when it can. */
export function staleContextUnavailable(
  coverage: StaleContextCoverage,
): { reason: string; unlockedBy: string | null } | null {
  if (coverage.known > 0) return null;
  if (coverage.total === 0) {
    return {
      reason: "Nothing to count: no retrieved item in this slice",
      unlockedBy: null,
    };
  }
  const top = coverage.unknown[0];
  const detail = coverage.unknown
    .map((u) => `${u.count} ${u.reasonCode}`)
    .join(", ");
  const doubt =
    coverage.ambiguous > 0 ? `${coverage.ambiguous} ambiguous` : null;
  return {
    reason: `No retrieved item has a known source state (0 of ${coverage.total}): ${[
      detail === "" ? null : detail,
      doubt,
    ]
      .filter((x) => x !== null)
      .join(", ")}`,
    unlockedBy: top?.unlockedBy ?? null,
  };
}
