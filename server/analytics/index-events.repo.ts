/**
 * Index and source events read from `span` and its child tables, as SQL fragments the data views
 * embed. There is no event table: an event is a fact of a span, and the history of a chunk or a
 * source is the ordered list of the spans that name it.
 *
 * - Chunk events (`chunkEvents`): the chunks an ingestion writes or deletes (`span_chunk` rows of
 *   the `upsert` and `delete` step spans, the C1 keys of the span) and the `index.change` events of
 *   an observer (`obs_*` columns, `obs_kind = 'index_event'`).
 * - Source events (`sourceEvents`): the `parse` and document `delete` step spans of an ingestion
 *   (the version and hash the span declares) and the `source.version` events of an observer. Record
 *   writes (`data.write` step spans and the records they name) are `recordWrites`.
 *
 * Every fragment reads the latest version of each span and pins the chain key. When the
 * environment has events of the pipeline they win over the observer's (`origin`); the caller
 * passes that as a boolean (`pipelineWins`). Ids are raw as the span declared them: both sides of a
 * join are raw, so nothing is bounded here.
 */
import { sql, type SQL } from "drizzle-orm";
import { z } from "zod";
import type { LedgerContext } from "../ledger";
import { atOrAfterFloor } from "../db/ledger-floor";
import { chainFilter, spanChainFilter, latestSpan } from "../trace/trace.repo";
import { dbOf, type Tx } from "../utils/tenant";

/**
 * True when the environment has events of the pipeline (a chunk write or delete, or a source
 * read). They win over the observer's events. The chunk side probes `span_chunk`, which
 * is small; the source side probes the documents a `parse` span names.
 */
export async function pipelineWins(
  tx: Tx,
  chain: LedgerContext,
): Promise<boolean> {
  const [row] = await dbOf(tx).execute<{ wins: boolean }>(sql`
    select exists (
             select 1 from span_chunk c
             cross join lateral (select 1 from span sp where sp.id = c.span_id
                                 and sp.step_kind in ('upsert', 'delete')
                                 and ${atOrAfterFloor("sp", chain)} limit 1) x
             where ${chainFilter("c", chain)}
           ) or exists (
             select 1 from span_artifact_ref r
             cross join lateral (select 1 from span sp where sp.id = r.span_id
                                 and sp.step_kind = 'parse'
                                 and ${atOrAfterFloor("sp", chain)} limit 1) x
             where ${chainFilter("r", chain)} and r.artifact_kind = 'document'
               and r.direction = 'output'
           ) as wins`);
  return z.object({ wins: z.boolean() }).parse(row).wins;
}

/**
 * The newest versions of the spans of `kinds` (a materialized CTE body, one row per span), and the
 * chunk rows of each, probed by `span_chunk_position_uq`. The version test runs once per span, and
 * the join order is fixed: a plan cannot re-run the spans per chunk row.
 */
function spansWithChunks(chain: LedgerContext, kinds: SQL, bounds: SQL): SQL {
  return sql`select sp.id, sp.seq, sp.trace_id, sp.span_id, sp.step_kind, sp.service_name,
        sp.ended_at, sp.started_at, sp.received_at, sp.step_source_id, sp.step_version_label,
        sp.step_version_hash, sp.step_id_mode, sp.step_chunker_version
      from span sp
      where ${spanChainFilter("sp", chain)} and ${kinds} ${bounds} and ${latestSpan("sp", chain)}`;
}

/** `from` clause: the spans of the CTE `spans` and, probed per span, their chunk rows `c`. */
const chunksOfSpans = (spans: string, chain: LedgerContext): SQL =>
  sql`from ${sql.raw(spans)} sp
      join lateral (select c.position, c.chunk_id, c.text_hash from span_chunk c
                    where c.span_id = sp.id and ${chainFilter("c", chain)}) c on true`;

/**
 * The chunk events of the environment, one row per chunk of a write or delete span that did not
 * fail. Columns: `seq`, `pos`, `origin`, `index_name`, `chunk_id`, `op` (a pipeline write is
 * `insert`), `observed_at`, `since`, `poll_interval_s`, `level`, `resync`, `text_hash`,
 * `source_id`, `source_version`, `source_hash`, `id_mode`, `chunker_version`, `key_origin`,
 * `trace_id`, `span_id`, `step_kind`, `service_name`, `key_seq`.
 *
 * The keys of an upsert come from the latest `chunk` span that declares the chunk id at or before
 * it, in any trace (`key_origin` `chunk`, `key_seq` that span); only when none does, from the
 * upsert (`write`). The writes are narrowed first; the chunk spans are read by the distinct chunk
 * ids left. `keys: false` reads none of this: the key columns, `key_origin` and `key_seq` are null.
 */
export function chunkEvents(
  chain: LedgerContext,
  options: {
    upTo?: string | null;
    /** Bounds the event time from below (inclusive); the history before it is not read. */
    from?: string | null;
    /** Bounds `received_at` (from inclusive, to exclusive): the read goes by the step-kind index. */
    received?: { from?: string | null; to?: string | null };
    chunkIds?: readonly string[];
    /**
     * Resolve the keys from the chunk spans (default). `false` is for a reader that never reads
     * `source_*`, `id_mode`, `chunker_version`, `key_origin` or `key_seq`.
     */
    keys?: boolean;
  } = {},
): SQL {
  const withKeys = options.keys ?? true;
  const upTo = options.upTo ?? null;
  const from = options.from ?? null;
  const ids = options.chunkIds;
  const receivedFrom = options.received?.from ?? null;
  const receivedTo = options.received?.to ?? null;
  const pipelineIds =
    ids === undefined
      ? sql``
      : sql`and c.chunk_id in (${sql.join(
          ids.map((i) => sql`${i}`),
          sql`, `,
        )})`;
  const at = sql`coalesce(sp.ended_at, sp.started_at, sp.received_at)`;
  const columns = sql`
      select sp.seq, c.position as pos, sp.trace_id, sp.span_id, sp.step_kind, sp.service_name,
             coalesce(nullif(sp.service_name, ''), 'pipeline') as index_name, c.chunk_id,
             ${at} as observed_at, nullif(c.text_hash, '') as text_hash,
             nullif(sp.step_source_id, '') as own_source, nullif(sp.step_version_label, '') as own_version,
             nullif(sp.step_version_hash, '') as own_hash, sp.step_id_mode as id_mode,
             nullif(sp.step_chunker_version, '') as own_chunker`;
  const writeBounds = sql`
        and sp.status <> 'error'
        and (${receivedTo}::timestamptz is null or sp.received_at < ${receivedTo}::timestamptz)
        and (${receivedFrom}::timestamptz is null or sp.received_at >= ${receivedFrom}::timestamptz)
        and (${upTo}::timestamptz is null or ${at} < ${upTo}::timestamptz)
        and (${from}::timestamptz is null or ${at} >= ${from}::timestamptz)`;
  const writes =
    ids === undefined
      ? sql`${columns}
      ${chunksOfSpans("lw", chain)}`
      : sql`${columns}
      from span_chunk c join span sp on sp.id = c.span_id
      where ${chainFilter("c", chain)} and ${atOrAfterFloor("sp", chain)} and sp.step_kind in ('upsert', 'delete') ${pipelineIds}
        ${writeBounds}
        and ${latestSpan("sp", chain)}`;
  // A read of the whole history reads the chunk spans in one pass (no probe per chunk id); any
  // other bound reads them by the chunk ids of the writes left.
  const wholeHistory =
    ids === undefined &&
    receivedFrom === null &&
    receivedTo === null &&
    from === null;
  const chunkSpans = wholeHistory
    ? sql`${columns}
      ${chunksOfSpans("lch", chain)}`
    : sql`${columns}
      from span_chunk c join span sp on sp.id = c.span_id and sp.step_kind = 'chunk'
      where ${chainFilter("c", chain)} and ${atOrAfterFloor("sp", chain)} and c.chunk_id in (select chunk_id from need)
        and sp.status <> 'error' and ${latestSpan("sp", chain)}`;
  const writeKinds = sql`sp.step_kind in ('upsert', 'delete')`;
  const chunkKinds = sql`sp.step_kind = 'chunk'`;
  const chunkBounds = sql`and sp.status <> 'error' and (${upTo}::timestamptz is null or ${at} < ${upTo}::timestamptz)`;
  const lw = sql`lw as materialized (${spansWithChunks(chain, writeKinds, writeBounds)})`;
  const lch = sql`lch as materialized (${spansWithChunks(chain, chunkKinds, chunkBounds)})`;
  const preNoKeys = ids === undefined ? sql`with ${lw}` : sql``;
  const pre = [
    ids === undefined ? lw : null,
    wholeHistory ? lch : null,
  ].flatMap((c) => (c === null ? [] : [sql`${c},`]));
  if (!withKeys) {
    return sql`
    ${preNoKeys}
    select e.seq, e.pos, 'pipeline'::text as origin, e.index_name, e.chunk_id,
           case when e.step_kind = 'delete' then 'delete' else 'insert' end as op,
           e.observed_at, null::timestamptz as since, null::float8 as poll_interval_s,
           case when e.text_hash is null then 'N1' else 'N2' end as level,
           false as resync, e.text_hash,
           null::text as source_id,
           null::text as source_version,
           null::text as source_hash,
           null::text as id_mode,
           null::text as chunker_version,
           null::text as key_origin,
           e.trace_id, e.span_id, e.step_kind, e.service_name, null::bigint as key_seq
    from (${writes}) e`;
  }
  return sql`
    with ${sql.join(pre, sql` `)}
    w as materialized (
      -- The writes and deletes of the read, narrowed by every bound.${writes}),
    need as materialized (select distinct chunk_id from w where step_kind = 'upsert'),
    ch as (
      -- The chunk spans of those chunk ids, in any trace, by the chunk index.
      ${chunkSpans}),
    raw as (select * from w union all select * from ch),
    keyed as (
      -- The keys of the latest chunk span at or before each row of the same chunk. One text per
      -- chunk row: its time (microseconds) and seq, the length of each key, then the keys (safe
      -- for any text). The window is by event time only, so a chunk span at the same time as the row counts; the key text breaks a tie by seq.
      select r.*, max(case when r.step_kind = 'chunk'
                           then lpad((extract(epoch from r.observed_at) * 1000000)::bigint::text, 20, '0')
                                || lpad(r.seq::text, 20, '0')
                                || lpad(length(coalesce(r.own_source, ''))::text, 8, '0')
                                || lpad(length(coalesce(r.own_version, ''))::text, 8, '0')
                                || lpad(length(coalesce(r.own_hash, ''))::text, 8, '0')
                                || lpad(length(coalesce(r.id_mode, ''))::text, 8, '0')
                                || coalesce(r.own_source, '') || coalesce(r.own_version, '')
                                || coalesce(r.own_hash, '') || coalesce(r.id_mode, '')
                                || coalesce(r.own_chunker, '') end collate "C")
                     over (partition by r.chunk_id collate "C" order by r.observed_at) as kv
      from raw r),
    sized as (
      select k.*, substr(k.kv, 41, 8)::int as ls, substr(k.kv, 49, 8)::int as lv,
             substr(k.kv, 57, 8)::int as lh, substr(k.kv, 65, 8)::int as lm
      from keyed k),
    keys as (
      select z.*, nullif(substr(z.kv, 73, z.ls), '') as k_source,
             nullif(substr(z.kv, 73 + z.ls, z.lv), '') as k_version,
             nullif(substr(z.kv, 73 + z.ls + z.lv, z.lh), '') as k_hash,
             nullif(substr(z.kv, 73 + z.ls + z.lv + z.lh, z.lm), '') as k_mode,
             nullif(substr(z.kv, 73 + z.ls + z.lv + z.lh + z.lm), '') as k_chunker,
             substr(z.kv, 21, 20)::bigint as k_seq
      from sized z)
    select e.seq, e.pos, 'pipeline'::text as origin, e.index_name, e.chunk_id,
           case when e.step_kind = 'delete' then 'delete' else 'insert' end as op,
           e.observed_at, null::timestamptz as since, null::float8 as poll_interval_s,
           case when e.text_hash is null then 'N1' else 'N2' end as level,
           false as resync, e.text_hash,
           case when e.step_kind = 'delete' then null
                when e.kv is not null then e.k_source else e.own_source end as source_id,
           case when e.step_kind = 'delete' then null
                when e.kv is not null then e.k_version else e.own_version end as source_version,
           case when e.step_kind = 'delete' then null
                when e.kv is not null then e.k_hash else e.own_hash end as source_hash,
           case when e.step_kind = 'delete' then null
                when e.kv is not null then e.k_mode else e.id_mode end as id_mode,
           case when e.step_kind = 'delete' then null
                when e.kv is not null then e.k_chunker else e.own_chunker end as chunker_version,
           case when e.step_kind = 'delete' then null
                when e.kv is not null then 'chunk' else 'write' end as key_origin,
           e.trace_id, e.span_id, e.step_kind, e.service_name,
           case when e.step_kind = 'upsert' and e.kv is not null then e.k_seq end as key_seq
    from keys e
    where e.step_kind <> 'chunk'
    `;
}

/**
 * The source events of the environment, one row per source read or delete of an ingestion. Columns: `seq`, `pos`, `origin`, `source_name`, `source_id`, `kind`
 * (`document`), `op`, `version`, `source_hash`, `level`, `observed_at`, `since`, `poll_interval_s`,
 * `resync`. A read of the pipeline is a source event on every run (changed or not): a reader that
 * wants changes compares it with the read before it. A document delete is a `delete` step span
 * with no chunk ids (a delete with chunk ids deletes those chunks only).
 */
export function sourceEvents(chain: LedgerContext): SQL {
  return sql`
    select sp.seq, 0 as pos, 'pipeline'::text as origin,
           coalesce(nullif(sp.service_name, ''), 'pipeline') as source_name,
           sp.step_source_id as source_id, 'document'::text as kind,
           case when sp.step_kind = 'delete' then 'delete' else 'update' end as op,
           nullif(sp.step_version_label, '') as version,
           nullif(sp.step_version_hash, '') as source_hash,
           case when nullif(sp.step_version_hash, '') is null then 'N1' else 'N2' end as level,
           coalesce(sp.ended_at, sp.started_at, sp.received_at) as observed_at,
           null::timestamptz as since, null::float8 as poll_interval_s, false as resync
    from span sp
    where ${spanChainFilter("sp", chain)} and sp.step_kind in ('parse', 'delete')
      and nullif(sp.step_source_id, '') is not null and sp.status <> 'error'
      and (sp.step_kind = 'parse' or not exists (
             select 1 from span_chunk c where c.span_id = sp.id))
      and ${latestSpan("sp", chain)}
    `;
}

/**
 * The record writes of the environment, one row per record a `data.write` span wrote (its
 * `span_artifact_ref` outputs of kind `record`, named `<data source>/<record id>`). A write that
 * failed changed nothing. Columns: `id` (the span row), `seq`, `pos`, `trace_id`, `span_id`, `parent_span_id`,
 * `source_name` (the service that wrote), `data_source`, `source_id`, `record_id`, `version`,
 * `observed_at`.
 */
export function recordWrites(
  chain: LedgerContext,
  options: { sourceId?: string } = {},
): SQL {
  const one =
    options.sourceId === undefined
      ? sql``
      : sql`and r.artifact_ref = ${options.sourceId}`;
  return sql`
    select sp.id, sp.seq, r.position as pos, sp.trace_id, sp.span_id, sp.parent_span_id,
           coalesce(nullif(sp.service_name, ''), 'pipeline') as source_name,
           sp.obs_data_source as data_source, r.artifact_ref as source_id,
           case when starts_with(r.artifact_ref, sp.obs_data_source || '/')
                then substr(r.artifact_ref, length(sp.obs_data_source) + 2)
                else r.artifact_ref end as record_id,
           nullif(r.version_label, '') as version,
           coalesce(sp.ended_at, sp.started_at, sp.received_at) as observed_at
    from span_artifact_ref r join span sp on sp.id = r.span_id
    where ${chainFilter("r", chain)} and ${atOrAfterFloor("sp", chain)} and r.artifact_kind = 'record' and r.direction = 'output' ${one}
      and sp.step_kind = 'data-write' and sp.obs_data_source is not null
      and sp.status <> 'error'
      and ${latestSpan("sp", chain)}`;
}

/** `timestamptz` column as an ISO 8601 UTC string (microseconds kept). */
export function isoSql(column: string): SQL {
  return sql`to_char(${sql.raw(column)} at time zone 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.US"Z"')`;
}
