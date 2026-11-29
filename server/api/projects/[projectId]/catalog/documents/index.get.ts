import { sql } from "drizzle-orm";
import { z } from "zod";
import { catalogQuerySchema, type DocumentsPage } from "#shared/catalog";
import {
  catalogPage,
  catalogRequest,
  countsSelect,
  documentRowSchema,
  pageSql,
  toCounts,
} from "../../../../../utils/catalog";
import { withTenant } from "../../../../../utils/tenant";

const coverageRow = z.object({
  retrieved: z.number().int(),
  without_source: z.number().int(),
});

/**
 * Documents the agents retrieved in a project, grouped by C1 `source_id`, most retrieved first
 * (keyset on retrieved, hash of the source id). Items with no `source_id` form one row with
 * `sourceId: null`, sorted last on the last page whatever its count. Only ids, versions and counts: never content.
 */
export default defineEventHandler(async (event): Promise<DocumentsPage> => {
  const { ctx, projectId, query, after, where } = await catalogRequest(
    event,
    catalogQuerySchema,
  );
  const groups = sql`
    select coalesce(source_id, '') as source_key,
      md5(coalesce(source_id, '')) as key_hash,
      count(distinct item_ref)::int as chunks, ${countsSelect}
    from consulted_item
    where ${where}
    group by coalesce(source_id, '')`;
  const [rows, coverage] = await withTenant(
    ctx,
    async (tx) =>
      Promise.all([
        tx.execute(
          pageSql(
            groups,
            after,
            query.limit,
            where,
            sql`source_md5 = p.key_hash`,
            sql`source_key = ''`,
          ),
        ),
        tx.execute(sql`
          select (count(*) filter (where first_in_turn))::int as retrieved,
            (count(*) filter (where first_in_turn and source_id is null))::int as without_source
          from consulted_item where ${where}`),
      ]),
    { projectId, snapshot: true },
  );
  const { page, nextCursor } = catalogPage(
    rows.map((r) => documentRowSchema.parse(r)),
    query.limit,
    after,
  );
  const cov = coverageRow.parse(coverage[0]);
  return {
    items: page.map((r) => ({
      sourceId: r.source_key === "" ? null : r.source_key,
      chunks: r.chunks,
      ...toCounts(r),
    })),
    nextCursor,
    coverage: { retrieved: cov.retrieved, withoutSource: cov.without_source },
  };
});
