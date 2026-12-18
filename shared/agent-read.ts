/** The stored name of a tool call that names no tool; every user-facing text says "Unnamed tool". */
export const UNNAMED_TOOL = "unknown";

/** One page of a list; `nextCursor` is null on the last page. */
export interface Page<T> {
  items: T[];
  nextCursor: string | null;
}

/** Keys of `ContextItemView.declaredSource` the UI shows (the source semconv keys, namespaced as sent). */
export const DECLARED_SOURCE_ID = "ctxflow.source_id";
export const DECLARED_SOURCE_VERSION = "ctxflow.source_version";
export const DECLARED_SOURCE_HASH = "ctxflow.source_hash";
/** Key of a record item: the data source the tool read from (the group of Records). */
export const DECLARED_DATA_SOURCE = "ctxflow.data.source";
