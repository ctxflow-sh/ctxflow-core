import { sql, type SQL } from "drizzle-orm";
import { z } from "zod";
import { projectParamsSchema, type catalogQuerySchema } from "#shared/catalog";
import { decodeCountCursor, encodeCountCursor } from "./page";
import type { TenantContext } from "./require-permission";
import { liveEnvironmentIds } from "./live-environment";
import { requirePermission } from "./require-permission";
import { withTenant } from "./tenant";
import { turnOfRowsCtes } from "../analytics/turn-sql";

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
  /** Items retrieved over the whole consulted set, and those with no source: the same on every row. */
  cov_retrieved: z.number().int(),
  cov_without_source: z.number().int(),
  ...rowCounts,
});

/** Row of the chunks query. */
export const chunkRowSchema = z.object({
  item_ref: z.string(),
  kind: z.string(),
  ...rowCounts,
});

/** Aggregates shared by both catalog queries, over `ci` (first_in_turn marks the row that counts). */
export const countsSelect = sql`
  (count(*) filter (where first_in_turn))::int as retrieved,
  count(distinct turn_id)::int as turns,
  max(retrieved_at) as last_retrieved_at,
  max(max(context_item_id)) over ()::text as as_of`;

/**
 * Wraps the grouped rows `groups` (columns `key_hash` and the counters, read from `ci`) into the
 * page query: keyset filter, sort, limit, and the versions of each row of the page (latest 20 by
 * retrieval time and their number). `ci` is the consulted items (`consultedItems`), evaluated
 * once. `keyOf` is the expression over a `ci` row that equals the `key_hash` of its group. `tail` (a predicate over `g`)
 * marks the one group that sorts after all others whatever its count; it is never part of a cursor
 * (it is the last row of the last page), so every page after the first still includes it and the
 * keyset stays strict.
 */
export function pageSql(
  items: SQL,
  groups: SQL,
  after: { count: number; key: string } | null,
  limit: number,
  keyOf: SQL,
  tail: SQL | null = null,
): SQL {
  const tailFirst = tail === null ? sql`` : sql`(${tail}), `;
  const tailOr = tail === null ? sql`` : sql`${tail} or `;
  return sql`
    with ci as materialized (${items}),
    g as (${groups}),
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
    ),
    vs as materialized (
      select ${keyOf} as kh, source_version as sv, max(retrieved_at) as last_at
      from ci
      where source_version is not null and ${keyOf} in (select key_hash from p)
      group by 1, 2
    )
    select p.*, v.versions, v.versions_count from p
    cross join lateral (
      select coalesce((array_agg(sv order by last_at desc, sv))[1:20], '{}') as versions,
        count(*)::int as versions_count
      from vs where vs.kh = p.key_hash
    ) v
    order by ${tailFirst}p.retrieved desc, p.key_hash`;
}

/**
 * Common start of the catalog endpoints: permission, project param,
 * filters, cursor and the consulted items. Throws 404 unless the project (and the
 * environment, when given) belongs to the caller's tenant.
 */
export async function catalogRequest<
  Q extends z.ZodType<z.infer<typeof catalogQuerySchema>>,
>(
  event: Parameters<typeof requirePermission>[0],
  querySchema: Q,
  itemFilter?: (query: z.infer<Q>) => SQL,
) {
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
    items: consultedItems(
      ctx,
      projectId,
      query,
      after?.asOf ?? null,
      itemFilter?.(query),
    ),
  };
}

/**
 * The consulted items of the catalog: one row per chunk a tool or retrieval span returned
 * (`span_document`) in the live environments of the project (or the one asked for), in the window
 * of the range on the time the span was received. The catalog lists documents and their chunks: a
 * record is no chunk and is listed by the Records view. `first_in_turn` marks the row that counts
 * for the counters: a chunk counts once per turn (the trace and the agent turn span of the call, as `windowTurnCtes`) however many calls returned it.
 * Columns: `environment_id`, `turn_id` (the turn key), `context_item_id` (the id of the row, for the
 * `asOf` bound), `kind`, `item_ref`, `source_id`, `source_version`, `retrieved_at`, `first_in_turn`.
 */
function consultedItems(
  ctx: TenantContext,
  projectId: string,
  query: z.infer<typeof catalogQuerySchema>,
  asOf: number | null,
  /** Extra predicate over `span` and `d`, applied before the first-in-turn window (it must keep whole partitions). */
  extra?: SQL,
): SQL {
  const parts: SQL[] = [
    sql`d.kind = 'chunk'`,
    sql`(span.tool_name is not null or span.tool_kind is not null)`,
  ];
  // The part of the filter the agent turns of the same spans share (alias `span` or `s`).
  const scope = (a: string): SQL[] => {
    const c = (name: string) => sql.raw(`${a}.${name}`);
    const out: SQL[] = [
      sql`${c("tenant_id")} = ${ctx.tenantId}`,
      sql`${c("project_id")} = ${projectId}`,
    ];
    out.push(
      query.environment === undefined
        ? // Project-wide reads see live environments only: a deleted one is hidden.
          sql`${c("environment_id")} in ${liveEnvironmentIds(ctx.tenantId, projectId)}`
        : sql`${c("environment_id")} = ${query.environment}`,
    );
    if (query.from !== undefined)
      out.push(
        sql`${c("received_at")} >= ${query.from.toISOString()}::timestamptz`,
      );
    if (query.to !== undefined)
      out.push(
        sql`${c("received_at")} < ${query.to.toISOString()}::timestamptz`,
      );
    return out;
  };
  parts.push(...scope("span"));
  if (asOf !== null) parts.push(sql`d.id <= ${asOf}`);
  if (extra !== undefined) parts.push(extra);
  const where = sql.join(parts, sql` and `);
  return sql`
    with ci_rows as materialized (
      select span.tenant_id, span.project_id, span.environment_id, span.trace_id, span.started_at,
        d.id as context_item_id, d.kind, d.item_ref,
        nullif(d.declared ->> 'ctxflow.source_id', '') as source_id,
        nullif(d.declared ->> 'ctxflow.source_version', '') as source_version,
        coalesce(span.started_at, span.received_at) as retrieved_at
      from span join span_document d on d.span_id = span.id
      where ${where}),
    ${turnOfRowsCtes("ci_rows", "context_item_id", sql.join(scope("s"), sql` and `))}
    select environment_id, trace_id || '/' || coalesce(turn_span, '') as turn_id, context_item_id, kind,
      item_ref, source_id, source_version, retrieved_at,
      (context_item_id = min(context_item_id) over (partition by environment_id, trace_id, turn_span, item_ref,
        source_id)) as first_in_turn
    from turned`;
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
