import { z } from "zod";
import {
  isoDateTimeOffset,
  pageInput,
  pageOutput,
} from "./contract/conventions";
import { versionFactsSchema } from "./lineage";

/** Filters of the catalog endpoints: an environment of the project and a retrieval time window. */
export const catalogQuerySchema = pageInput.extend({
  environment: z.string().min(1).optional(),
  /** Inclusive. Retrieval time is the time the span that returned the item was received. */
  from: isoDateTimeOffset.optional(),
  /** Exclusive. */
  to: isoDateTimeOffset.optional(),
});

/**
 * Query of `GET .../catalog/chunks`: the document is either a declared `source_id` (`source`) or the
 * items that declared none (`unknownSource=true`); exactly one of the two.
 */
export const chunksQuerySchema = catalogQuerySchema
  .extend({
    source: z.string().min(1).max(4096).optional(),
    unknownSource: z.boolean().optional(),
  })
  .refine((q) => (q.source !== undefined) !== (q.unknownSource === true), {
    message: "Pass either source or unknownSource=true",
  });

/**
 * Counters shared by the documents and the chunks of the catalog. A chunk counts once per turn,
 * however many tool calls (search, rerank, a repeated search) returned it in that turn, so
 * `retrieved <= turns x chunks` always holds.
 */
const catalogCountsShape = {
  /** Distinct (turn, `item_ref`) pairs: how many times the agent was handed the item(s). */
  retrieved: z.number().int(),
  /** Distinct turns that retrieved it. */
  turns: z.number().int(),
  /** ISO 8601 time of the latest retrieval. */
  lastRetrievedAt: z.iso.datetime(),
  /** At most the 20 latest declared `source_version` values seen, newest first. */
  versions: z.array(z.string()),
  /** How many distinct versions were seen in all. */
  versionsCount: z.number().int(),
};

/** A document, as identified by the declared `source_id`; `sourceId` is null for the unknown source. */
const catalogDocumentSchema = z.object({
  ...catalogCountsShape,
  sourceId: z.string().nullable(),
  /** Title the instrumentation declared for the document; null when none. */
  sourceTitle: z.string().nullable(),
  /** Facts of each entry of `versions`, same order; null where not computable (the unknown source). */
  versionFacts: z.array(versionFactsSchema.nullable()),
  /** The series of the source was looked up (the request named an environment): a null fact then means "not read by the ingestion". */
  versionsLookedUp: z.boolean(),
  /** Distinct chunks (`item_ref`) seen. */
  chunks: z.number().int(),
});

/** A chunk or record, as identified by its `item_ref`. */
const catalogChunkSchema = z.object({
  ...catalogCountsShape,
  itemRef: z.string(),
  kind: z.string(),
});
export type CatalogChunk = z.infer<typeof catalogChunkSchema>;

/**
 * Page of the catalog, sorted by `retrieved` descending, then by a hash of the id. Every page is
 * computed on live data: counts can shift between pages while data is being ingested. The cursor
 * carries `asOf`, the highest context item id seen by the first page, which limits most of that
 * (later pages ignore items with a higher id), but it is best effort, not a snapshot: ids are not
 * allocated in commit order, so an item with a lower id can still appear late.
 */
export const catalogChunksPageSchema = pageOutput(catalogChunkSchema);
export type CatalogPage<T> = z.infer<
  ReturnType<typeof pageOutput<z.ZodType<T>>>
>;

/** Documents page, with how many retrievals declared no source (coverage signal). */
export const documentsPageSchema = pageOutput(catalogDocumentSchema).extend({
  coverage: z.object({
    retrieved: z.number().int(),
    withoutSource: z.number().int(),
  }),
});
export type DocumentsPage = z.infer<typeof documentsPageSchema>;
