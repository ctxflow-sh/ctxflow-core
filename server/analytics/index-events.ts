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
import type { TenantTx } from "../utils/tenant";

/** The chain key of a table or view with the chain-key columns, as a filter on `alias`. */
export function chainFilter(alias: string, chain: LedgerContext): SQL {
  const a = sql.raw(alias);
  return sql`${a}.tenant_id = ${chain.tenantId} and ${a}.project_id = ${chain.projectId} and ${a}.environment_id = ${chain.environmentId}`;
}

/**
 * A row `alias` of `span` that is the latest version of its span (the table keeps one row per
 * received event). One probe of `span_identity_idx`, so run it on rows that are already narrowed.
 */
export function latestSpan(alias: string, chain: LedgerContext): SQL {
  const a = sql.raw(alias);
  return sql`not exists (select 1 from span l where ${chainFilter("l", chain)}
    and l.trace_id = ${a}.trace_id and l.span_id = ${a}.span_id and l.seq > ${a}.seq)`;
}

/** Which origin the readers keep: the pipeline's events, or any origin while there are none. */
export function winningOrigin(alias: string, pipelineWins: boolean): SQL {
  return pipelineWins ? sql`${sql.raw(alias)}.origin = 'pipeline'` : sql`true`;
}

/**
 * True when the environment has events of the pipeline (a chunk write or delete, or a source
 * read). They win over the observer's events (ADR-013). The chunk side probes `span_chunk`, which
 * is small; the source side probes the documents a `parse` span names.
 */
export async function pipelineWins(
  tx: TenantTx,
  chain: LedgerContext,
): Promise<boolean> {
  const [row] = await tx.execute<{ wins: boolean }>(sql`
    select exists (
             select 1 from span_chunk c
             cross join lateral (select 1 from span sp where sp.id = c.span_id
                                 and sp.step_kind in ('upsert', 'delete') limit 1) x
             where ${chainFilter("c", chain)}
           ) or exists (
             select 1 from span_artifact_ref r
             cross join lateral (select 1 from span sp where sp.id = r.span_id
                                 and sp.step_kind = 'parse' limit 1) x
             where ${chainFilter("r", chain)} and r.artifact_kind = 'document'
               and r.direction = 'output'
           ) as wins`);
  return z.object({ wins: z.boolean() }).parse(row).wins;
}

/**
 * The chunk events of the environment, one row per chunk of a write or delete span and per
 * observer event. Columns: `seq`, `pos` (their order inside one time), `origin`, `index_name`,
 * `chunk_id`, `op` (a pipeline write is `insert`; a reader turns it into an update when the chunk
 * had an event before), `observed_at`, `since`, `poll_interval_s`, `level`, `resync`, `text_hash`,
 * `source_id`, `source_version`, `source_hash`, `id_mode`. A pipeline event is exact: no `since`, no
 * poll interval, never a baseline. A span that failed changed nothing: it is no event. The C1 keys
 * of a write are those the write span declares.
 *
 * `upTo` (exclusive) bounds the event time; `chunkIds` restricts to those chunks. Both narrow the
 * read before anything is computed.
 */
export function chunkEvents(
  chain: LedgerContext,
  options: {
    upTo?: string | null;
    /** Bounds the event time from below (inclusive); the history before it is not read. */
    from?: string | null;
    chunkIds?: readonly string[];
    /** The environment has pipeline events: they win, so the observer branch is not read. */
    pipelineOnly?: boolean;
  } = {},
): SQL {
  const upTo = options.upTo ?? null;
  const from = options.from ?? null;
  const ids = options.chunkIds;
  const pipelineIds =
    ids === undefined
      ? sql``
      : sql`and c.chunk_id in (${sql.join(
          ids.map((i) => sql`${i}`),
          sql`, `,
        )})`;
  const observerIds =
    ids === undefined
      ? sql``
      : sql`and sp.obs_chunk_id in (${sql.join(
          ids.map((i) => sql`${i}`),
          sql`, `,
        )})`;
  return sql`
    select sp.seq, c.position as pos, 'pipeline'::text as origin,
           coalesce(nullif(sp.service_name, ''), 'pipeline') as index_name, c.chunk_id,
           case when sp.step_kind = 'delete' then 'delete' else 'insert' end as op,
           coalesce(sp.ended_at, sp.started_at, sp.received_at) as observed_at,
           null::timestamptz as since, null::float8 as poll_interval_s,
           case when nullif(c.text_hash, '') is null then 'N1' else 'N2' end as level,
           false as resync, nullif(c.text_hash, '') as text_hash,
           case when sp.step_kind = 'delete' then null else nullif(sp.step_source_id, '') end as source_id,
           case when sp.step_kind = 'delete' then null else nullif(sp.step_version_label, '') end as source_version,
           case when sp.step_kind = 'delete' then null else nullif(sp.step_version_hash, '') end as source_hash,
           sp.step_id_mode as id_mode
    from span_chunk c join span sp on sp.id = c.span_id
    where ${chainFilter("c", chain)} and sp.step_kind in ('upsert', 'delete')
      and sp.status <> 'error' ${pipelineIds}
      and (${upTo}::timestamptz is null
           or coalesce(sp.ended_at, sp.started_at, sp.received_at) < ${upTo}::timestamptz)
      and (${from}::timestamptz is null
           or coalesce(sp.ended_at, sp.started_at, sp.received_at) >= ${from}::timestamptz)
      and ${latestSpan("sp", chain)}
    ${
      options.pipelineOnly === true
        ? sql``
        : sql`union all
    select o.seq, 0 as pos, 'observer'::text, o.obs_index_name, o.obs_chunk_id, o.obs_op,
           o.obs_observed_at, o.obs_since, o.obs_poll_interval_s, o.obs_level,
           coalesce(o.obs_resync, false), nullif(o.obs_text_hash, ''),
           nullif(o.obs_source_id, ''), nullif(o.obs_source_version, ''),
           nullif(o.obs_source_hash, ''), o.obs_id_mode
    from (select distinct on (sp.obs_event_id) sp.*
          from span sp
          where ${chainFilter("sp", chain)} and sp.obs_kind = 'index_event'
            and sp.obs_chunk_id is not null and sp.obs_index_name is not null ${observerIds}
            and (${upTo}::timestamptz is null or sp.obs_observed_at < ${upTo}::timestamptz)
            and (${from}::timestamptz is null or sp.obs_observed_at >= ${from}::timestamptz)
            and ${latestSpan("sp", chain)}
          order by sp.obs_event_id, sp.seq) o`
    }`;
}

/**
 * The source events of the environment, one row per source read or delete of an ingestion and per
 * observer event. Columns: `seq`, `pos`, `origin`, `source_name`, `source_id`, `kind`
 * (`document`), `op`, `version`, `source_hash`, `level`, `observed_at`, `since`, `poll_interval_s`,
 * `resync`. A read of the pipeline is a source event on every run (changed or not): a reader that
 * wants changes compares it with the read before it. A document delete is a `delete` step span
 * with no chunk ids. Observer events are `obs_kind = 'source_event'`.
 */
export function sourceEvents(
  chain: LedgerContext,
  options: { pipelineOnly?: boolean } = {},
): SQL {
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
    where ${chainFilter("sp", chain)} and sp.step_kind in ('parse', 'delete')
      and nullif(sp.step_source_id, '') is not null and sp.status <> 'error'
      and (sp.step_kind = 'parse' or not exists (
             select 1 from span_chunk c where c.span_id = sp.id))
      and ${latestSpan("sp", chain)}
    ${
      options.pipelineOnly === true
        ? sql``
        : sql`union all
    select o.seq, 0, 'observer'::text, o.obs_source_name, o.obs_source_id,
           coalesce(o.obs_source_kind, 'document'), o.obs_op, nullif(o.obs_version, ''),
           nullif(o.obs_source_hash, ''), o.obs_level, o.obs_observed_at, o.obs_since,
           o.obs_poll_interval_s, coalesce(o.obs_resync, false)
    from (select distinct on (sp.obs_event_id) sp.*
          from span sp
          where ${chainFilter("sp", chain)} and sp.obs_kind = 'source_event'
            and sp.obs_source_id is not null and sp.obs_source_name is not null
            and ${latestSpan("sp", chain)}
          order by sp.obs_event_id, sp.seq) o`
    }`;
}

/**
 * The record writes of the environment, one row per record a `data.write` span wrote (its
 * `span_artifact_ref` outputs of kind `record`, named `<data source>/<record id>`). A write that
 * failed changed nothing. Columns: `seq`, `pos`, `trace_id`, `span_id`, `parent_span_id`,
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
    select sp.seq, r.position as pos, sp.trace_id, sp.span_id, sp.parent_span_id,
           coalesce(nullif(sp.service_name, ''), 'pipeline') as source_name,
           sp.obs_data_source as data_source, r.artifact_ref as source_id,
           case when starts_with(r.artifact_ref, sp.obs_data_source || '/')
                then substr(r.artifact_ref, length(sp.obs_data_source) + 2)
                else r.artifact_ref end as record_id,
           nullif(r.version_label, '') as version,
           coalesce(sp.ended_at, sp.started_at, sp.received_at) as observed_at
    from span_artifact_ref r join span sp on sp.id = r.span_id
    where ${chainFilter("r", chain)} and r.artifact_kind = 'record' and r.direction = 'output' ${one}
      and sp.step_kind = 'data-write' and sp.obs_data_source is not null
      and sp.status <> 'error'
      and ${latestSpan("sp", chain)}`;
}

/** `timestamptz` column as an ISO 8601 UTC string (microseconds kept). */
export function isoSql(column: string): SQL {
  return sql`to_char(${sql.raw(column)} at time zone 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.US"Z"')`;
}
