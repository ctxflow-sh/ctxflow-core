import { z } from "zod";
import { pageQuerySchema } from "./agent-read";
import type { VersionFacts } from "./lineage";

/** Project of the catalog endpoints. */
export const projectParamsSchema = z.object({ projectId: z.string().min(1) });

/** Filters of the catalog endpoints: an environment of the project and a retrieval time window. */
export const catalogQuerySchema = pageQuerySchema.extend({
  environment: z.string().min(1).optional(),
  /** Inclusive. Retrieval time is the start of the turn (the creation time of the item if the turn has no start). */
  from: z.coerce.date().optional(),
  /** Exclusive. */
  to: z.coerce.date().optional(),
});

/**
 * Query of `GET .../catalog/chunks`: the document is either a C1 `source_id` (`source`) or the
 * items that declared none (`unknownSource=true`); exactly one of the two.
 */
export const chunksQuerySchema = catalogQuerySchema
  .extend({
    source: z.string().min(1).max(4096).optional(),
    unknownSource: z
      .enum(["true", "false"])
      .transform((v) => v === "true")
      .optional(),
  })
  .refine((q) => (q.source !== undefined) !== (q.unknownSource === true), {
    message: "Pass either source or unknownSource=true",
  });

/**
 * Counters shared by the documents and the chunks of the catalog. A chunk counts once per turn,
 * however many tool calls (search, rerank, a repeated search) returned it in that turn, so
 * `retrieved <= turns x chunks` always holds.
 */
interface CatalogCounts {
  /** Distinct (turn, `item_ref`) pairs: how many times the agent was handed the item(s). */
  retrieved: number;
  /** Distinct turns that retrieved it. */
  turns: number;
  /** ISO 8601 time of the latest retrieval. */
  lastRetrievedAt: string;
  /** At most the 20 latest C1 `source_version` values seen, newest first. */
  versions: string[];
  /** How many distinct versions were seen in all. */
  versionsCount: number;
}

/** A document, as identified by the C1 `source_id`; `sourceId` is null for the unknown source. */
interface CatalogDocument extends CatalogCounts {
  sourceId: string | null;
  /** Title the instrumentation declared for the document (task 5-2); null until then. */
  sourceTitle: string | null;
  /** Facts of each entry of `versions`, same order; null where not computable (the unknown source). */
  versionFacts: (VersionFacts | null)[];
  /** The series of the source was looked up (the request named an environment): a null fact then means "not read by the ingestion". */
  versionsLookedUp: boolean;
  /** Distinct chunks (`item_ref`) seen. */
  chunks: number;
}

/** A chunk or record, as identified by its `item_ref`. */
export interface CatalogChunk extends CatalogCounts {
  itemRef: string;
  kind: string;
}

/**
 * Page of the catalog, sorted by `retrieved` descending, then by a hash of the id. Every page is
 * computed on live data: counts can shift between pages while data is being ingested. The cursor
 * carries `asOf`, the highest context item id seen by the first page, which limits most of that
 * (later pages ignore items with a higher id), but it is best effort, not a snapshot: ids are not
 * allocated in commit order, so an item with a lower id can still appear late.
 */
export interface CatalogPage<T> {
  items: T[];
  nextCursor: string | null;
}

/** Documents page, with how many retrievals declared no source (coverage signal). */
export interface DocumentsPage extends CatalogPage<CatalogDocument> {
  coverage: { retrieved: number; withoutSource: number };
}
