/**
 * Lineage of a retrieved context item: was the chunk in the index at the time of the retrieval
 * (chunk validity) and was its source still the published one (source state). The reader
 * (`go/internal/analytics`) returns the codes; the words for them live here. A code the API adds
 * and this table lacks fails the type check where the app indexes the table.
 */

/** One sentence per reason code, in the words the UI and the omissions show. */
export const LINEAGE_REASON_TEXT = {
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
} as const satisfies Record<string, string>;

/** A reason code of a lineage verdict (chunk validity or source state). */
export type LineageReasonCode = keyof typeof LINEAGE_REASON_TEXT;
