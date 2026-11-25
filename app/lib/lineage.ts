import type { C4ReasonCode } from "#shared/lineage";

/**
 * Plain wording of the C4 verdict (was the chunk in the index at the retrieval time?), by reason
 * code. The reason code decides the words: `ambiguous` has three causes the reader can act on.
 */
export const C4_LABEL: Record<C4ReasonCode, string> = {
  in_interval: "in the index at that time",
  deleted_before_t: "removed from the index before",
  not_indexed_yet: "not yet indexed",
  never_observed: "no write of it seen before",
  no_index_signal: "no index writes seen",
  not_a_chunk: "not an indexed chunk",
  no_retrieval_time: "retrieval time unknown",
  within_poll_window: "index state ambiguous (poll window)",
  resync_gap: "index state ambiguous (resync gap)",
  multiple_indexes: "index state ambiguous (indexes disagree)",
  not_verifiable: "not verifiable (no id, no text)",
  content_mismatch: "content differs from what was written",
  hash_ambiguous: "several chunks share its text",
};
