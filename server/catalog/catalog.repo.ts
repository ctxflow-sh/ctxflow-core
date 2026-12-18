import { and, eq, isNull, sql, type SQL } from "drizzle-orm";
import { ledgerFloorTextSql } from "../db/ledger-floor";
import { environment } from "../db/schema";
import { z } from "zod";
import type { catalogQuerySchema } from "#shared/catalog";
import { sourceTitles, sourceVersions } from "../analytics/display-facts.repo";
import { dbOf, type Tx } from "../utils/tenant";

type CatalogQuery = z.infer<typeof catalogQuerySchema>;
/** The cursor of a catalog page, decoded. */
export interface CatalogCursor {
  count: number;
  key: string;
  asOf: number;
}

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
const documentRowSchema = z.object({
  source_key: z.string(),
  chunks: z.number().int(),
  /** Items retrieved over the whole consulted set, and those with no source: the same on every row. */
  cov_retrieved: z.number().int(),
  cov_without_source: z.number().int(),
  ...rowCounts,
});

/** Row of the chunks query. */
const chunkRowSchema = z.object({
  item_ref: z.string(),
  kind: z.string(),
  ...rowCounts,
});

/** Aggregates shared by both catalog queries, over `ci` (first_in_turn marks the row that counts). */
const countsSelect = sql`
  (count(*) filter (where first_in_turn))::int as retrieved,
  count(distinct turn_id)::int as turns,
  max(retrieved_at) as last_retrieved_at,
  max(max(document_id)) over ()::text as as_of`;

/**
 * Wraps the grouped rows `groups` (columns `key_hash` and the counters, read from `ci`) into the
 * page query: keyset filter, sort, limit, and the versions of each row of the page (latest 20 by
 * retrieval time and their number). `ci` is the retrieved chunks (`retrievedChunks`), evaluated
 * once. `keyOf` is the expression over a `ci` row that equals the `key_hash` of its group. `tail` (a predicate over `g`)
 * marks the one group that sorts after all others whatever its count; it is never part of a cursor
 * (it is the last row of the last page), so every page after the first still includes it and the
 * keyset stays strict.
 */
function pageSql(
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

/** An environment a catalog read covers and its retention floor (null without retention). */
interface EnvironmentFloor {
  id: string;
  floor: string | null;
}

/**
 * The environments a catalog read covers: the one asked for, else the live ones of the project (a
 * deleted environment is hidden: RLS hides its row, not the rows under it).
 */
async function environmentFloors(
  uow: Tx,
  tenantId: string,
  projectId: string,
  asked: string | undefined,
): Promise<EnvironmentFloor[]> {
  const rows = await dbOf(uow)
    .select({
      id: environment.id,
      floor: ledgerFloorTextSql(environment.ledgerRetentionDays),
    })
    .from(environment)
    .where(
      and(
        eq(environment.tenantId, tenantId),
        eq(environment.projectId, projectId),
        asked === undefined
          ? isNull(environment.deletedAt)
          : eq(environment.id, asked),
      ),
    );
  return asked !== undefined && rows.length === 0
    ? [{ id: asked, floor: null }]
    : rows;
}

/**
 * The retrieved chunks of the catalog: one row per chunk a tool or retrieval span returned
 * (`span_document`) in the live environments of the project (or the one asked for), in the window
 * of the range on the time the span was received. The catalog lists documents and their chunks: a
 * record is no chunk and is listed by the Records view. `first_in_turn` marks the row that counts
 * for the counters: a chunk counts once per turn (a trace) however many calls returned it.
 * Columns: `environment_id`, `turn_id` (the trace), `document_id` (the id of the row, for the
 * `asOf` bound), `kind`, `item_ref`, `source_id`, `source_version`, `retrieved_at`, `first_in_turn`.
 */
function retrievedChunks(
  tenantId: string,
  projectId: string,
  floors: readonly EnvironmentFloor[],
  query: CatalogQuery,
  asOf: number | null,
  /** Extra predicate over `span` and `d`, applied before the first-in-turn window (it must keep whole partitions). */
  extra?: SQL,
): SQL {
  const parts: SQL[] = [
    sql`span.tenant_id = ${tenantId}`,
    sql`span.project_id = ${projectId}`,
    sql`d.kind = 'chunk'`,
    sql`(span.tool_name is not null or span.tool_kind is not null)`,
  ];
  // One range per environment (its retention floor), so each narrows on the received index.
  parts.push(
    floors.length === 0
      ? sql`false`
      : sql`(${sql.join(
          floors.map((e) =>
            e.floor === null
              ? sql`span.environment_id = ${e.id}`
              : sql`(span.environment_id = ${e.id} and span.received_at >= ${e.floor}::timestamptz)`,
          ),
          sql` or `,
        )})`,
  );
  if (query.from !== undefined) {
    parts.push(
      sql`span.received_at >= ${new Date(query.from).toISOString()}::timestamptz`,
    );
  }
  if (query.to !== undefined) {
    parts.push(
      sql`span.received_at < ${new Date(query.to).toISOString()}::timestamptz`,
    );
  }
  if (asOf !== null) parts.push(sql`d.id <= ${asOf}`);
  if (extra !== undefined) parts.push(extra);
  const where = sql.join(parts, sql` and `);
  return sql`
    select span.environment_id, span.trace_id as turn_id, d.id as document_id, d.kind,
      d.item_ref, nullif(d.declared ->> 'ctxflow.source_id', '') as source_id,
      nullif(d.declared ->> 'ctxflow.source_version', '') as source_version,
      coalesce(span.started_at, span.received_at) as retrieved_at,
      (d.id = min(d.id) over (partition by span.environment_id, span.trace_id, d.item_ref,
        nullif(d.declared ->> 'ctxflow.source_id', ''))) as first_in_turn
    from span join span_document d on d.span_id = span.id
    where ${where}`;
}

/** True when the project (and the environment, when given) belongs to the tenant. */
export async function projectVisible(
  uow: Tx,
  tenantId: string,
  projectId: string,
  environmentId: string | undefined,
): Promise<boolean> {
  const rows = await dbOf(uow).execute(sql`
    select 1 from project p
    where p.tenant_id = ${tenantId} and p.id = ${projectId}
      and (${environmentId ?? null}::text is null or exists (
        select 1 from environment e
        where e.tenant_id = p.tenant_id and e.project_id = p.id
          and e.id = ${environmentId ?? null}))`);
  return rows.length > 0;
}

/** One page of documents (grouped by source) with the versions and titles of the page's sources. */
export async function documentsPage(
  uow: Tx,
  tenantId: string,
  projectId: string,
  query: CatalogQuery,
  after: CatalogCursor | null,
) {
  const tx = dbOf(uow);
  const floors = await environmentFloors(
    uow,
    tenantId,
    projectId,
    query.environment,
  );
  const items = retrievedChunks(
    tenantId,
    projectId,
    floors,
    query,
    after?.asOf ?? null,
  );
  const groups = sql`
    select coalesce(source_id, '') as source_key,
      md5(coalesce(source_id, '')) as key_hash,
      count(distinct item_ref)::int as chunks, ${countsSelect},
      (sum(count(*) filter (where first_in_turn)) over ())::int as cov_retrieved,
      (sum(count(*) filter (where first_in_turn and source_id is null)) over ())::int as cov_without_source
    from ci
    group by coalesce(source_id, '')`;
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
  const rows = pageRows.map((r) => documentRowSchema.parse(r));
  // Display facts: the version numbers and the declared titles of the documents of this page.
  const scope = {
    tenantId,
    projectId,
    environmentId: query.environment ?? null,
    ...(floors[0]?.floor == null ? {} : { floor: floors[0].floor }),
  };
  const pageIds = rows
    .slice(0, query.limit)
    .flatMap((r) => (r.source_key === "" ? [] : [r.source_key]));
  const versions = await sourceVersions(tx, scope, pageIds, "document");
  const titles = await sourceTitles(tx, scope, pageIds);
  return { rows, versions, titles };
}

/** One page of the chunks of a document (a source, or the unknown source when `source` is undefined). */
export async function chunksPage(
  uow: Tx,
  tenantId: string,
  projectId: string,
  query: CatalogQuery & { source?: string },
  after: CatalogCursor | null,
) {
  // The source is one of the partition keys of the first-in-turn window, so it narrows the read.
  const floors = await environmentFloors(
    uow,
    tenantId,
    projectId,
    query.environment,
  );
  const items = retrievedChunks(
    tenantId,
    projectId,
    floors,
    query,
    after?.asOf ?? null,
    sql`coalesce(nullif(d.declared ->> 'ctxflow.source_id', ''), '') = ${query.source ?? ""}`,
  );
  const groups = sql`
      select item_ref, min(kind) as kind, md5(item_ref) as key_hash, ${countsSelect}
      from ci
      group by item_ref`;
  const rows = await dbOf(uow).execute(
    pageSql(items, groups, after, query.limit, sql`md5(item_ref)`),
  );
  return rows.map((r) => chunkRowSchema.parse(r));
}
