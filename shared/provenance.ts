/**
 * Texts of the provenance graph: the chain of an item, an artifact or a pipeline run, walked
 * backward (where it came from) or forward (what came of it). The graph itself is `ProvenanceGraph`
 * of the generated client. Nothing here carries content: only ids, versions, declared names, counts and states.
 */

/** One sentence per reason, for the line the chain shows (no content, no ids). */
export const LINK_REASON_TEXT = {
  latest_at_read: "no newer version had been written when it was read",
  newer_version: "a newer version was written before it was read",
  deleted: "it was deleted before it was read",
  no_version: "its version is not known",
  not_written_before_read: "no write of this version was seen before the read",
  unclear_later_write:
    "another write came after it and the two cannot be ordered",
  no_retrieval_time: "the time of the read is not known",
} as const;
export const CHAIN_REASON_TEXT = {
  judged_current: "no link had a newer version when the item was read",
  newer_version: "a newer version of a link was written before the read",
  deleted: "a link was deleted before the read",
  chain_cut: "the chain is longer than what was checked",
  unclear: "some links cannot be ordered against the read",
  no_versions: "no link has a known version",
  ambiguous_item: "the item matches more than one artifact",
  no_retrieval_time: "the time of the read is not known",
} as const;
