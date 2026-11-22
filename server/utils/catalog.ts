import { sql, type SQL } from "drizzle-orm";
import { z } from "zod";
import { catalogQuerySchema } from "#shared/catalog";
import { decodeCountCursor, encodeCountCursor } from "./page";
import type { TenantContext } from "./require-permission";
import { requirePermission } from "./require-permission";
import { withTenant } from "./tenant";

/** Counters of one catalog row as Postgres returns them. */
const rowCounts = {
  retrieved: z.number().int(),
  turns: z.number().int(),
  used: z.number().int(),
  assessed: z.number().int(),
  last_retrieved_at: z.coerce.date(),
  versions: z.array(z.string()),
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

/** Aggregates shared by both catalog queries, over `consulted_item`. */
export const countsSelect = sql`
  count(*)::int as retrieved,
  count(distinct turn_id)::int as turns,
  sum(used)::int as used,
  sum(assessed)::int as assessed,
  max(retrieved_at) as last_retrieved_at,
  coalesce(array_agg(distinct source_version order by source_version)
    filter (where source_version is not null), '{}') as versions`;

/** Keyset condition for rows sorted by `retrieved` descending, then `key` ascending. */
export function afterCursor(
  after: { count: number; key: string } | null,
  keyColumn: SQL,
): SQL {
  return after === null
    ? sql`true`
    : sql`(retrieved < ${after.count}
        or (retrieved = ${after.count} and ${keyColumn} > ${after.key}))`;
}

/**
 * Common start of the catalog endpoints: permission, params (router params are URL-decoded),
 * filters, cursor and the WHERE of `consulted_item`. Throws 404 unless the project (and the
 * environment, when given) belongs to the caller's tenant.
 */
export async function catalogRequest<
  P extends z.ZodType<{ projectId: string }>,
>(event: Parameters<typeof requirePermission>[0], paramsSchema: P) {
  const ctx = await requirePermission(event, { project: ["read"] });
  const params = await getValidatedRouterParams(event, paramsSchema.parse, {
    decode: true,
  });
  const query = await getValidatedQuery(event, catalogQuerySchema.parse);
  const { projectId } = params;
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
  return {
    ctx,
    params,
    query,
    after: query.cursor === undefined ? null : decodeCountCursor(query.cursor),
    where: catalogWhere(ctx, projectId, query),
  };
}

/** WHERE conditions on `consulted_item` shared by the catalog queries. */
function catalogWhere(
  ctx: TenantContext,
  projectId: string,
  query: z.infer<typeof catalogQuerySchema>,
): SQL {
  const parts: SQL[] = [
    sql`tenant_id = ${ctx.tenantId}`,
    sql`project_id = ${projectId}`,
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
  return sql.join(parts, sql` and `);
}

/** Cuts the extra row fetched to know whether there is a next page, and builds the cursor. */
export function catalogPage<T extends { retrieved: number }>(
  rows: T[],
  limit: number,
  key: (row: T) => string,
): { page: T[]; nextCursor: string | null } {
  const page = rows.slice(0, limit);
  const last = page.at(-1);
  return {
    page,
    nextCursor:
      rows.length > limit && last
        ? encodeCountCursor(last.retrieved, key(last))
        : null,
  };
}
