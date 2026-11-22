import { createHash } from "node:crypto";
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
 * Chunks (and records) of one document of the catalog, most retrieved first. The document is
 * `?source=<C1 source_id>` (any characters, URL-encoded as a query value) or
 * `?unknownSource=true` for the items that declared none. Never content.
 */
export default defineEventHandler(
  async (event): Promise<CatalogPage<CatalogChunk>> => {
    const { ctx, projectId, query, after, where } = await catalogRequest(
      event,
      chunksQuerySchema,
    );
    const source = query.source ?? "";
    // The hash is what the index answers; the exact comparison rules out collisions.
    // eslint-disable-next-line sonarjs/hashing -- not security: md5 matches the database column `source_md5`, only a lookup key
    const inSource = sql`source_md5 = ${createHash("md5").update(source).digest("hex")}
      and coalesce(source_id, '') = ${source}`;
    const groups = sql`
      select item_ref, min(kind) as kind, md5(item_ref) as key_hash, ${countsSelect}
      from consulted_item
      where ${where} and ${inSource}
      group by item_ref`;
    const rows = await withTenant(
      ctx,
      (tx) =>
        tx.execute(
          pageSql(
            groups,
            after,
            query.limit,
            sql`${where} and ${inSource}`,
            sql`item_ref = p.item_ref`,
          ),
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
