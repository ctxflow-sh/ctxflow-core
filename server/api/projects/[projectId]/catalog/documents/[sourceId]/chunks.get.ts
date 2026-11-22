import { sql } from "drizzle-orm";
import {
  UNKNOWN_SOURCE,
  documentParamsSchema,
  type CatalogChunk,
  type CatalogPage,
} from "#shared/catalog";
import {
  afterCursor,
  catalogPage,
  catalogRequest,
  chunkRowSchema,
  countsSelect,
} from "../../../../../../utils/catalog";
import { withTenant } from "../../../../../../utils/tenant";

/**
 * Chunks (and records) of one document of the catalog, most retrieved first. `sourceId` is the
 * URL-encoded C1 `source_id`, or `~unknown` for the items that declared none. Never content.
 */
export default defineEventHandler(
  async (event): Promise<CatalogPage<CatalogChunk>> => {
    const { ctx, params, query, after, where } = await catalogRequest(
      event,
      documentParamsSchema,
    );
    const source =
      params.sourceId === UNKNOWN_SOURCE
        ? sql`source_id is null`
        : sql`source_id = ${params.sourceId}`;
    const rows = await withTenant(
      ctx,
      (tx) =>
        tx.execute(sql`
          select * from (
            select item_ref, min(kind) as kind, ${countsSelect}
            from consulted_item
            where ${where} and ${source}
            group by item_ref
          ) c
          where ${afterCursor(after, sql`item_ref`)}
          order by retrieved desc, item_ref
          limit ${query.limit + 1}`),
      { projectId: params.projectId, snapshot: true },
    );
    const { page, nextCursor } = catalogPage(
      rows.map((r) => chunkRowSchema.parse(r)),
      query.limit,
      (r) => r.item_ref,
    );
    return {
      items: page.map((r) => ({
        itemRef: r.item_ref,
        kind: r.kind,
        retrieved: r.retrieved,
        turns: r.turns,
        used: r.used,
        assessed: r.assessed,
        lastRetrievedAt: r.last_retrieved_at.toISOString(),
        versions: r.versions,
      })),
      nextCursor,
    };
  },
);
