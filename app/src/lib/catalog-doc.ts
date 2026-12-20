import type { AnalyticsCatalogDocumentsBody as DocumentsPage } from "@/generated/api/types.gen";

/** A document row of the consulted catalog. */
export type CatalogDoc = DocumentsPage["items"][number];

/** The `doc` query value of the retrievals that declared no source. */
const UNATTRIBUTED_DOC = "__unattributed__";

/** How a document is named in the `doc` query of the catalog: its source id, else {@link UNATTRIBUTED_DOC}. */
export function docKey(doc: CatalogDoc): string {
  return doc.sourceId ?? UNATTRIBUTED_DOC;
}
