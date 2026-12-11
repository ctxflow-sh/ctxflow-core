import { sql } from "drizzle-orm";
import { catalogQuerySchema, type DocumentsPage } from "#shared/catalog";
import { versionKey } from "#shared/version-key";
import {
  catalogPage,
  catalogRequest,
  countsSelect,
  documentRowSchema,
  pageSql,
  toCounts,
} from "../../../../../utils/catalog";
import {
  sourceTitles,
  sourceVersions,
  versionFactsOf,
} from "../../../../../analytics/display-facts";
import { withTenant } from "../../../../../utils/tenant";

/**
 * Documents the agents retrieved in a project, grouped by C1 `source_id`, most retrieved first
 * (keyset on retrieved, hash of the source id). Items with no `source_id` form one row with
 * `sourceId: null`, sorted last on the last page whatever its count. Only ids, versions and counts: never content.
 */
export default defineEventHandler(async (event): Promise<DocumentsPage> => {
  const { ctx, projectId, query, after, items } = await catalogRequest(
    event,
    catalogQuerySchema,
  );
  const groups = sql`
    select coalesce(source_id, '') as source_key,
      md5(coalesce(source_id, '')) as key_hash,
      count(distinct item_ref)::int as chunks, ${countsSelect},
      (sum(count(*) filter (where first_in_turn)) over ())::int as cov_retrieved,
      (sum(count(*) filter (where first_in_turn and source_id is null)) over ())::int as cov_without_source
    from ci
    group by coalesce(source_id, '')`;
  const [rows, versions, titles] = await withTenant(
    ctx,
    async (tx) => {
      const pageRows = await tx.execute(
        pageSql(
          items,
          groups,
          after,
          query.limit,
          sql`md5(coalesce(source_id, ''))`,
          sql`source_key = ''`,
        ),
      );
      const parsed = pageRows.map((r) => documentRowSchema.parse(r));
      // Display facts: the version numbers and the declared titles of the documents of this page.
      const scope = {
        tenantId: ctx.tenantId,
        projectId,
        environmentId: query.environment ?? null,
      };
      const pageIds = parsed
        .slice(0, query.limit)
        .flatMap((r) => (r.source_key === "" ? [] : [r.source_key]));
      const versions = await sourceVersions(tx, scope, pageIds, "document");
      const titles = await sourceTitles(tx, scope, pageIds);
      return [parsed, versions, titles] as const;
    },
    { projectId, snapshot: true },
  );
  const { page, nextCursor } = catalogPage(rows, query.limit, after);
  // The coverage counts the whole consulted set, the same on every row; an empty page has none.
  const cov = rows[0] ?? { cov_retrieved: 0, cov_without_source: 0 };
  return {
    items: page.map((r) => ({
      sourceId: r.source_key === "" ? null : r.source_key,
      chunks: r.chunks,
      sourceTitle:
        r.source_key === "" ? null : (titles.get(r.source_key) ?? null),
      versionsLookedUp: query.environment !== undefined,
      versionFacts: r.versions.map((v) =>
        r.source_key === ""
          ? null
          : versionFactsOf(versions.get(r.source_key), versionKey(v, null)),
      ),
      ...toCounts(r),
    })),
    nextCursor,
    coverage: {
      retrieved: cov.cov_retrieved,
      withoutSource: cov.cov_without_source,
    },
  };
});
