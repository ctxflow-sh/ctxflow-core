import { sql } from "drizzle-orm";
import {
  chunksQuerySchema,
  type CatalogChunk,
  type CatalogPage,
} from "#shared/catalog";
import {
  catalogPage,
  catalogRequest,
  chunkRowSchema,
  countsSelect,
  pageSql,
  toCounts,
} from "../../../../utils/catalog";
import { withTenant } from "../../../../utils/tenant";

/**
 * Chunks of one document of the catalog, most retrieved first. The document is
 * `?source=<C1 source_id>` (any characters, URL-encoded as a query value) or
 * `?unknownSource=true` for the items that declared none. Never content.
 */
export default defineEventHandler(
  async (event): Promise<CatalogPage<CatalogChunk>> => {
    // The source is one of the partition keys of the first-in-turn window, so it narrows the read.
    const { ctx, projectId, query, after, items } = await catalogRequest(
      event,
      chunksQuerySchema,
      (q) =>
        sql`coalesce(nullif(d.declared ->> 'ctxflow.source_id', ''), '') = ${q.source ?? ""}`,
    );
    const groups = sql`
      select item_ref, min(kind) as kind, md5(item_ref) as key_hash, ${countsSelect}
      from ci
      group by item_ref`;
    const rows = await withTenant(
      ctx,
      (tx) =>
        tx.execute(
          pageSql(items, groups, after, query.limit, sql`md5(item_ref)`),
        ),
      { projectId, snapshot: true },
    );
    const { page, nextCursor } = catalogPage(
      rows.map((r) => chunkRowSchema.parse(r)),
      query.limit,
      after,
    );
    return {
      items: page.map((r) => ({
        itemRef: r.item_ref,
        kind: r.kind,
        ...toCounts(r),
      })),
      nextCursor,
    };
  },
);
