import { sql } from "drizzle-orm";
import { z } from "zod";
import { projectParamsSchema, type DocumentsPage } from "#shared/catalog";
import {
  afterCursor,
  catalogPage,
  catalogRequest,
  countsSelect,
  documentRowSchema,
} from "../../../../../utils/catalog";
import { withTenant } from "../../../../../utils/tenant";

const coverageRow = z.object({
  retrieved: z.number().int(),
  without_source: z.number().int(),
});

/**
 * Documents the agents retrieved in a project, grouped by C1 `source_id`, most retrieved first
 * (keyset on retrieved, source id). Items with no `source_id` form one row with `sourceId: null`.
 * Only ids, versions and counts: never content.
 */
export default defineEventHandler(async (event): Promise<DocumentsPage> => {
  const { ctx, params, query, after, where } = await catalogRequest(
    event,
    projectParamsSchema,
  );
  const [rows, coverage] = await withTenant(
    ctx,
    async (tx) =>
      Promise.all([
        tx.execute(sql`
          select * from (
            select coalesce(source_id, '') as source_key,
              count(distinct item_ref)::int as chunks, ${countsSelect}
            from consulted_item
            where ${where}
            group by 1
          ) d
          where ${afterCursor(after, sql`source_key`)}
          order by retrieved desc, source_key
          limit ${query.limit + 1}`),
        tx.execute(sql`
          select count(*)::int as retrieved,
            (count(*) filter (where source_id is null))::int as without_source
          from consulted_item where ${where}`),
      ]),
    { projectId: params.projectId, snapshot: true },
  );
  const { page, nextCursor } = catalogPage(
    rows.map((r) => documentRowSchema.parse(r)),
    query.limit,
    (r) => r.source_key,
  );
  const cov = coverageRow.parse(coverage[0]);
  return {
    items: page.map((r) => ({
      sourceId: r.source_key === "" ? null : r.source_key,
      chunks: r.chunks,
      retrieved: r.retrieved,
      turns: r.turns,
      used: r.used,
      assessed: r.assessed,
      lastRetrievedAt: r.last_retrieved_at.toISOString(),
      versions: r.versions,
    })),
    nextCursor,
    coverage: { retrieved: cov.retrieved, withoutSource: cov.without_source },
  };
});
