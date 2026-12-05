import { sql, type SQL } from "drizzle-orm";
import { z } from "zod";
import { projectParamsSchema, type catalogQuerySchema } from "#shared/catalog";
import { decodeCountCursor, encodeCountCursor } from "./page";
import type { TenantContext } from "./require-permission";
import { liveEnvironmentIds } from "./live-environment";
import { requirePermission } from "./require-permission";
import { withTenant } from "./tenant";

/** Counters of one catalog row as Postgres returns them. */
const rowCounts = {
  retrieved: z.number().int(),
  turns: z.number().int(),
  last_retrieved_at: z.coerce.date(),
  versions: z.array(z.string()),
  versions_count: z.number().int(),
  key_hash: z.string(),
  as_of: z.coerce.number().int(),
};

/** Row of the documents query (`source_key` is `''` for the unknown source). */
export const documentRowSchema = z.object({
  source_key: z.string(),
  chunks: z.number().int(),
  ...rowCounts,
});

/** Row of the chunks query. */
export const chunkRowSchema = z.object({
  item_ref: z.string(),
  kind: z.string(),
  ...rowCounts,
});

/** Aggregates shared by both catalog queries, over `consulted_item` (first_in_turn marks the row that counts). */
export const countsSelect = sql`
  (count(*) filter (where first_in_turn))::int as retrieved,
  count(distinct turn_id)::int as turns,
  max(retrieved_at) as last_retrieved_at,
  max(max(context_item_id)) over ()::text as as_of`;

/**
 * Wraps the grouped rows `groups` (columns `key_hash` and the counters) into the page query:
 * keyset filter, sort, limit, and the versions of each row of the page (latest 20 by retrieval
 * time and their number). `sameKey` tells which `consulted_item` rows (alias `ci`) belong to the
 * group `g`. `tail` (a predicate over `g`) marks the one group that sorts after all others whatever
 * its count; it is never part of a cursor (it is the last row of the last page), so every page
 * after the first still includes it and the keyset stays strict.
 */
export function pageSql(
  groups: SQL,
  after: { count: number; key: string } | null,
  limit: number,
  where: SQL,
  sameKey: SQL,
  tail: SQL | null = null,
): SQL {
  const tailFirst = tail === null ? sql`` : sql`(${tail}), `;
  const tailOr = tail === null ? sql`` : sql`${tail} or `;
  return sql`
    with g as (${groups}),
    p as (
      select * from g
      where ${
        after === null
          ? sql`true`
          : sql`(${tailOr}retrieved < ${after.count}
              or (retrieved = ${after.count} and key_hash > ${after.key}))`
      }
      order by ${tailFirst}retrieved desc, key_hash
      limit ${limit + 1}
    )
    select p.*, v.versions, v.versions_count from p
    cross join lateral (
      select coalesce((array_agg(sv order by last_at desc, sv))[1:20], '{}') as versions,
        count(*)::int as versions_count
      from (
        select source_version as sv, max(retrieved_at) as last_at
        from consulted_item ci
        where ${where} and ${sameKey} and source_version is not null
        group by 1
      ) s
    ) v
    order by ${tailFirst}p.retrieved desc, p.key_hash`;
}

/**
 * Common start of the catalog endpoints: permission, project param,
 * filters, cursor and the WHERE of `consulted_item`. Throws 404 unless the project (and the
 * environment, when given) belongs to the caller's tenant.
 */
export async function catalogRequest<
  Q extends z.ZodType<z.infer<typeof catalogQuerySchema>>,
>(event: Parameters<typeof requirePermission>[0], querySchema: Q) {
  const ctx = await requirePermission(event, { project: ["read"] });
  const { projectId } = await getValidatedRouterParams(
    event,
    projectParamsSchema.parse,
  );
  const query: z.infer<Q> = await getValidatedQuery(event, querySchema.parse);
  const found = await withTenant(
    ctx,
    async (tx) => {
      const rows = await tx.execute(sql`
        select 1 from project p
        where p.tenant_id = ${ctx.tenantId} and p.id = ${projectId}
          and (${query.environment ?? null}::text is null or exists (
            select 1 from environment e
            where e.tenant_id = p.tenant_id and e.project_id = p.id
              and e.id = ${query.environment ?? null}))`);
      return rows.length > 0;
    },
    { projectId },
  );
  if (!found) {
    throw createError({ statusCode: 404, statusMessage: "Project not found" });
  }
  const after =
    query.cursor === undefined ? null : decodeCountCursor(query.cursor);
  return {
    ctx,
    projectId,
    query,
    after,
    where: catalogWhere(ctx, projectId, query, after?.asOf ?? null),
  };
}

/**
 * WHERE conditions on `consulted_item` shared by the catalog queries. The catalog lists documents
 * and their chunks: a record (`kind = 'record'`) is no chunk and is listed by the Records view.
 */
function catalogWhere(
  ctx: TenantContext,
  projectId: string,
  query: z.infer<typeof catalogQuerySchema>,
  asOf: number | null,
): SQL {
  const parts: SQL[] = [
    sql`tenant_id = ${ctx.tenantId}`,
    sql`project_id = ${projectId}`,
    sql`kind = 'chunk'`,
    // Project-wide reads see live environments only: a deleted one is hidden (CA2).
    sql`environment_id in ${liveEnvironmentIds(ctx.tenantId, projectId)}`,
  ];
  if (query.environment !== undefined) {
    parts.push(sql`environment_id = ${query.environment}`);
  }
  if (query.from !== undefined) {
    parts.push(sql`retrieved_at >= ${query.from.toISOString()}::timestamptz`);
  }
  if (query.to !== undefined) {
    parts.push(sql`retrieved_at < ${query.to.toISOString()}::timestamptz`);
  }
  if (asOf !== null) parts.push(sql`context_item_id <= ${asOf}`);
  return sql.join(parts, sql` and `);
}

/** Wire counters (`CatalogCounts`) of a row of the catalog queries. */
export function toCounts(r: z.infer<z.ZodObject<typeof rowCounts>>) {
  return {
    retrieved: r.retrieved,
    turns: r.turns,
    lastRetrievedAt: r.last_retrieved_at.toISOString(),
    versions: r.versions,
    versionsCount: r.versions_count,
  };
}

/** Cuts the extra row fetched to know whether there is a next page, and builds the cursor. */
export function catalogPage<
  T extends { retrieved: number; key_hash: string; as_of: number },
>(
  rows: T[],
  limit: number,
  after: { asOf: number } | null,
): { page: T[]; nextCursor: string | null } {
  const page = rows.slice(0, limit);
  const last = page.at(-1);
  return {
    page,
    nextCursor:
      rows.length > limit && last
        ? encodeCountCursor(
            last.retrieved,
            last.key_hash,
            after?.asOf ?? last.as_of,
          )
        : null,
  };
}
