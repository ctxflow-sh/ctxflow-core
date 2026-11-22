import { z } from "zod";
import { pageQuerySchema } from "./agent-read";

/** Path segment that stands for the items that declared no C1 `source_id`. */
export const UNKNOWN_SOURCE = "~unknown";

/** Project of the catalog endpoints. */
export const projectParamsSchema = z.object({ projectId: z.string().min(1) });

/** Chunks of one document; `sourceId` is the URL-decoded C1 `source_id`, or `UNKNOWN_SOURCE`. */
export const documentParamsSchema = projectParamsSchema.extend({
  sourceId: z.string().min(1),
});

/** Filters of the catalog endpoints: an environment of the project and a retrieval time window. */
export const catalogQuerySchema = pageQuerySchema.extend({
  environment: z.string().min(1).optional(),
  from: z.coerce.date().optional(),
  to: z.coerce.date().optional(),
});

/** Counters shared by the documents and the chunks of the catalog. */
interface CatalogCounts {
  /** Context items returned to the agent (one per retrieval of the item). */
  retrieved: number;
  /** Distinct turns that retrieved it. */
  turns: number;
  /** Usage assessments with `used = true`. */
  used: number;
  /** Usage assessments of the retrieved items (`used / assessed` is the usage rate). */
  assessed: number;
  /** ISO 8601 time. */
  lastRetrievedAt: string;
  /** C1 `source_version` values seen, sorted. */
  versions: string[];
}

/** A document, as identified by the C1 `source_id`; `sourceId` is null for the unknown source. */
interface CatalogDocument extends CatalogCounts {
  sourceId: string | null;
  /** Distinct chunks (`item_ref`) seen. */
  chunks: number;
}

/** A chunk or record, as identified by its `item_ref`. */
export interface CatalogChunk extends CatalogCounts {
  itemRef: string;
  kind: string;
}

/** Page of the catalog, sorted by `retrieved` descending, then by id. */
export interface CatalogPage<T> {
  items: T[];
  nextCursor: string | null;
}

/** Documents page, with how many retrievals declared no source (coverage signal). */
export interface DocumentsPage extends CatalogPage<CatalogDocument> {
  coverage: { retrieved: number; withoutSource: number };
}
