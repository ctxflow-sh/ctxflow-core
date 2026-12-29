import type { RouteLocationRaw } from "vue-router";
import type { AnalyticsCatalogDocumentsBody as DocumentsPage } from "@/generated/api/types.gen";

/** A document row of the consulted catalog. */
export type CatalogDoc = DocumentsPage["items"][number];

/** The `doc` query value of the retrievals that declared no source. */
const UNATTRIBUTED_DOC = "__unattributed__";

/** How a document is named in the `doc` query of the catalog: its source id, else {@link UNATTRIBUTED_DOC}. */
export function docKey(doc: CatalogDoc): string {
  return doc.sourceId ?? UNATTRIBUTED_DOC;
}

/**
 * The conversations that retrieved a document, in the range its counts were read for: `range` is the range of
 * the URL, and a conversation that started before it but was active in it is listed too.
 */
export function documentConversationsTo(
  path: string,
  sourceId: string,
  range: Record<string, string>,
): RouteLocationRaw {
  return {
    path,
    query: { ...range, document: sourceId, dateMode: "active" },
  };
}
