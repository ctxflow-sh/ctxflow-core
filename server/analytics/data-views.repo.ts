/**
 * Data views of an environment: index health and source freshness, computed at read time
 * from the chunk and source events of `span` (`index-events.repo.ts`: the ingestion's write, delete and
 * parse spans, and the observer's `obs_*` rows), signals S9 and S10. A figure whose signal is
 * missing is `unavailable` with the signal that unlocks it, never 0. Pure functions of the
 * database: the caller opens the tenant transaction (`withTenant`, with the project).
 *
 * Time rules: "now" figures are computed at `to`, or at the query time without one.
 * An event is inside the range when `from <= observed_at < to`. A chunk is live at T when its
 * last event before T is not a delete.
 */
import { validation } from "../errors";
import { sql, type SQL } from "drizzle-orm";
import { z } from "zod";
import type { SignalId } from "#shared/capabilities";
import { OBSERVER_LEVELS } from "#shared/lineage";
import { MAX_WINDOW_MS } from "#shared/call-operations";
import {
  CONTENT_HASHES_UNLOCK,
  OBSERVER_DOCS,
  appliedRange,
  available,
  ratioOf,
  unavailable,
  type DailyChange,
  type DailyChanges,
  type DataViewQuery,
  type Figure,
  type IdStabilityRow,
  type IndexCoverage,
  type IndexHealth,
  type LagStats,
  type RecordsQuery,
  type RecordVersionsPage,
  type RecordVersionsQuery,
  type RecordsRead,
  type Ratio,
  type SourceFreshness,
  type SourceRow,
  type SourcesQuery,
} from "#shared/data-views";
import {
  missingSignalsReason,
  missingSignalsUnlockedBy,
} from "#shared/metrics";
import { versionKey } from "#shared/version-key";
import { decodeJsonCursor } from "../utils/page";
import { presentSignals } from "./metrics.repo";
import { withoutJit } from "./lineage.repo";
import {
  sourceTitles,
  sourceVersions,
  versionFactsOf,
} from "./display-facts.repo";
import type { LedgerContext } from "../ledger";
import { chainFilter, latestSpan } from "../trace/trace.repo";
import {
  chunkEvents,
  isoSql,
  pipelineWins,
  recordWrites,
  sourceEvents,
} from "./index-events.repo";
import { spanWindowFilters } from "./slice.repo";
import { dbOf, type Tx } from "../utils/tenant";

const DAY_MS = 86_400_000;
/** Longest series the page draws (one bar per day). */
const MAX_SERIES_DAYS = 366;

/** `timestamptz` column as an ISO 8601 UTC string (microseconds kept). */
const iso = isoSql;

const timestamp = z.string().min(1);
const count = z.number().int();

/** Reason and unlock of a figure that needs signals the environment lacks. */
function missingSignals(
  signals: readonly SignalId[],
  present: ReadonlySet<SignalId>,
): { reason: string; unlockedBy: string; docsPath: string | null } | null {
  const missing = signals.filter((s) => !present.has(s));
  const first = missing[0];
  if (first === undefined) return null;
  return {
    reason: missingSignalsReason(missing),
    unlockedBy: missingSignalsUnlockedBy(missing),
    docsPath:
      first === "index-writes" || first === "source-reads"
        ? OBSERVER_DOCS[first]
        : null,
  };
}

const eventKindsRow = z.object({
  has_document: z.boolean(),
  has_record: z.boolean(),
});

/**
 * The signals of the environment as the document views read them. S10 has no type, but a
 * `record` write gives it too: the sources and the lag are about documents, so S10 counts here
 * only when a document event exists (a source read or a document delete of an ingestion),
 * or when S10 is there and no record write is (the same rule as `has_s10` for a document item in
 * SQL).
 */
async function documentSignals(
  tx: Tx,
  chain: LedgerContext,
): Promise<Set<SignalId>> {
  const present = await presentSignals(tx, chain);
  const [row] = (
    await dbOf(tx).execute(sql`
      select exists (
               select 1 from span s where ${chainFilter("s", chain)}
                 and s.step_kind in ('parse', 'delete') and nullif(s.step_source_id, '') is not null) as has_document,
             exists (select 1 from span_artifact_ref r
                     where ${chainFilter("r", chain)} and r.artifact_kind = 'record') as has_record`)
  ).map((r) => eventKindsRow.parse(r));
  if (row === undefined) return present;
  if (row.has_document || (present.has("source-reads") && !row.has_record)) {
    present.add("source-reads");
  } else {
    present.delete("source-reads");
  }
  return present;
}

/** Why a figure is `unavailable`: the reason, what unlocks it and the guide section. */
interface Why {
  reason: string;
  unlockedBy: string | null;
  docsPath: string | null;
}

/** The `unavailable` figure of a `Why`. */
function na<T>(why: Why): Figure<T> {
  return unavailable<T>(why.reason, why.unlockedBy, why.docsPath);
}

// ---------------------------------------------------------------------------------------------
// Index health
// ---------------------------------------------------------------------------------------------

const coverageRow = z.object({
  index_name: z.string(),
  level: z.enum(OBSERVER_LEVELS),
  live: count,
  covered: count,
});

/** C1 coverage of the chunks live at `at`, per index and in total (M1). */
async function readCoverage(
  tx: Tx,
  chain: LedgerContext,
  at: string,
): Promise<IndexHealth["coverage"]> {
  // The last event of each chunk before `at`: the chunk is live when it is not a delete.
  const rows = await dbOf(tx).execute(sql`
    with last as (
      select distinct on (e.index_name, e.chunk_id) e.index_name, e.op, e.level,
             e.source_id, e.source_version
      from (${chunkEvents(chain, { upTo: at })}) e
      order by e.index_name, e.chunk_id, e.observed_at desc, e.seq desc, e.pos desc)
    select index_name, min(level) as level, count(*)::int as live,
           (count(*) filter (where source_id is not null and source_version is not null))::int as covered
    from last
    where op <> 'delete'
    group by index_name order by index_name`);
  const parsed = rows.map((r) => coverageRow.parse(r));
  const indexes: IndexCoverage[] = parsed.map((row) => ({
    indexName: row.index_name,
    level: row.level,
    liveChunks: row.live,
    coverage: available(ratioOf(row.covered, row.live)),
  }));
  if (indexes.length === 0) {
    return {
      indexes,
      total: unavailable("No live chunks at the end of this range.", null),
    };
  }
  const live = parsed.reduce((n, r) => n + r.live, 0);
  const covered = parsed.reduce((n, r) => n + r.covered, 0);
  return { indexes, total: available(ratioOf(covered, live)) };
}

const OBSERVER_NOT_READ =
  "Computed from the polls of an observer, which no instrumentation sends today: the figure is not read from the spans.";

/** M2 needs the history of each chunk of an observer; it is not read from the spans. */
const idStability = (): Figure<IdStabilityRow[]> =>
  unavailable<IdStabilityRow[]>(
    OBSERVER_NOT_READ,
    CONTENT_HASHES_UNLOCK,
    OBSERVER_DOCS["index-writes"],
  );

const dailyRow = z.object({
  day: z.string(),
  inserts: count,
  updates: count,
  deletes: count,
  baselines: count,
});

/** The window of the daily series: the query's range, capped at the last 366 days of it. */
function seriesWindow(query: DataViewQuery): {
  from: Date;
  to: Date;
  capped: boolean;
} {
  const to = new Date(query.to);
  let from = new Date(query.from);
  const earliest = new Date(to.getTime() - MAX_SERIES_DAYS * DAY_MS);
  const capped = from < earliest;
  if (capped) from = earliest;
  return { from, to, capped };
}

/** Inserts, updates and deletes per UTC day over the series window; `resync` events apart. */
async function readDaily(
  tx: Tx,
  chain: LedgerContext,
  query: DataViewQuery,
): Promise<Figure<DailyChanges>> {
  const win = seriesWindow(query);
  const rows = await dbOf(tx).execute(sql`
    -- A pipeline write is an insert: it is an update when the chunk had an event before it. The
    -- history up to the end of the window is read once and each chunk's events go through one
    -- window pass; only the events inside the window are counted. (A semi-join of the chunks of
    -- the window against this CTE is planned as a nested loop over CTE scans, quadratic.)
    with allh as materialized (
      select e.index_name, e.chunk_id, e.observed_at, e.seq, e.pos, e.op, e.resync, e.origin
      from (${chunkEvents(chain, { upTo: win.to.toISOString(), keys: false })}) e),
    h as materialized (
      select e.*, (lag(e.op) over (partition by e.index_name, e.chunk_id
                                   order by e.observed_at, e.seq, e.pos)) is not null as had_prior
      from allh e),
    d as (
      select e.observed_at,
             case when e.origin = 'pipeline' and e.op = 'insert' and e.had_prior
                  then 'update' else e.op end as op,
             e.resync
      from h e
      where e.observed_at >= ${win.from.toISOString()}::timestamptz
        and e.observed_at < ${win.to.toISOString()}::timestamptz)
    select to_char(e.observed_at at time zone 'UTC', 'YYYY-MM-DD') as day,
           (count(*) filter (where e.op = 'insert' and not e.resync))::int as inserts,
           (count(*) filter (where e.op = 'update' and not e.resync))::int as updates,
           (count(*) filter (where e.op = 'delete' and not e.resync))::int as deletes,
           (count(*) filter (where e.resync))::int as baselines
    from d e
    group by 1`);
  if (rows.length === 0) {
    return unavailable("No index events in this range.", null);
  }
  const byDay = new Map(
    rows.map((r) => {
      const row = dailyRow.parse(r);
      return [row.day, row] as const;
    }),
  );
  const days: DailyChange[] = [];
  const first = Math.floor(win.from.getTime() / DAY_MS) * DAY_MS;
  for (let t = first; t < win.to.getTime(); t += DAY_MS) {
    const day = new Date(t).toISOString().slice(0, 10);
    const row = byDay.get(day);
    const inserts = row?.inserts ?? 0;
    const updates = row?.updates ?? 0;
    const deletes = row?.deletes ?? 0;
    days.push({
      day,
      inserts,
      updates,
      deletes,
      total: inserts + updates + deletes,
      baselines: row?.baselines ?? 0,
    });
  }
  const label = win.capped
    ? `Last ${MAX_SERIES_DAYS} days (the series is capped)`
    : undefined;
  return available({
    range: appliedRange(
      win.from.toISOString(),
      win.to.toISOString(),
      win.capped,
      label,
    ),
    total: days.reduce((n, d) => n + d.total, 0),
    peak: Math.max(...days.map((d) => d.total)),
    days,
  });
}

const PIPELINE_LAG =
  "Not measured from the pipeline: it reads a source when it runs, not when the source changed, so a lag would only show the run time. Never approximated.";

const lag = (pipeline: boolean): Figure<LagStats> =>
  pipeline
    ? unavailable<LagStats>(PIPELINE_LAG, null)
    : unavailable<LagStats>(
        OBSERVER_NOT_READ,
        CONTENT_HASHES_UNLOCK,
        OBSERVER_DOCS["source-reads"],
      );

/** The lag figure of the signals present: it needs S9 (index) and S10 (source), and is never measured from spans. */
function lagFigure(
  present: ReadonlySet<SignalId>,
  pipeline: boolean,
): Figure<LagStats> {
  const noIndex = missingSignals(["index-writes"], present);
  if (noIndex !== null)
    return na<LagStats>(
      missingSignals(["index-writes", "source-reads"], present) ?? noIndex,
    );
  const noSource = missingSignals(["source-reads"], present);
  return noSource === null ? lag(pipeline) : na<LagStats>(noSource);
}

/**
 * Only the lag of the index (what the Health tile reads): the same figure as `indexHealth(...).lag`
 * without its coverage and daily series, which read the chunk history and are not used there.
 */
export async function indexLag(
  tx: Tx,
  chain: LedgerContext,
): Promise<Figure<LagStats>> {
  const present = await documentSignals(tx, chain);
  return lagFigure(present, await pipelineWins(tx, chain));
}

/**
 * Health of the index of the environment `chain`: C1 coverage of the live chunks, ID stability,
 * changes per day and lag from the source, over `from` (inclusive) and `to` (exclusive).
 */
export async function indexHealth(
  tx: Tx,
  chain: LedgerContext,
  query: DataViewQuery,
): Promise<IndexHealth> {
  await withoutJit(tx);
  const pipeline = await pipelineWins(tx, chain);
  const present = await documentSignals(tx, chain);
  const asOf = new Date(query.to);
  const base = {
    environmentId: chain.environmentId,
    asOf: asOf.toISOString(),
    range: appliedRange(query.from, query.to),
  };
  const noIndex = missingSignals(["index-writes"], present);
  if (noIndex !== null) {
    return {
      ...base,
      coverage: { indexes: [], total: na<Ratio>(noIndex) },
      idStability: na<IdStabilityRow[]>(noIndex),
      daily: na<DailyChanges>(noIndex),
      lag: lagFigure(present, pipeline),
    };
  }
  const to = asOf.toISOString();
  return {
    ...base,
    coverage: await readCoverage(tx, chain, to),
    idStability: idStability(),
    daily: await readDaily(tx, chain, query),
    lag: lagFigure(present, pipeline),
  };
}

// ---------------------------------------------------------------------------------------------
// Source freshness
// ---------------------------------------------------------------------------------------------

const sourceRow = z.object({
  rn: count,
  source_name: z.string(),
  source_id: z.string(),
  version: z.string().nullable(),
  hash: z.string().nullable(),
  level: z.enum(OBSERVER_LEVELS),
  op: z.enum(["insert", "update", "delete"]),
  last_changed_at: timestamp.nullable(),
  first_observed_at: timestamp,
  chunks: count,
  /** True/false at N2 (and for a deleted source); null when unknown (N1). */
  up_to_date: z.boolean().nullable(),
  unknown_why: z
    .enum(["source_n1", "index_no_hash", "pipeline_no_hash"])
    .nullable(),
  deleted_indexed: z.boolean(),
});

const totalsRow = z.object({
  observed: count,
  changed: count,
  deleted_indexed: count,
  behind: count,
});

/** Cursor of a page: the position in the sorted list and the instant the list is computed at. */
function decodeSourcesCursor(cursor: string): { offset: number; asOf: Date } {
  const [offset, asOfMs] = decodeJsonCursor(cursor);
  if (
    typeof offset !== "number" ||
    !Number.isSafeInteger(offset) ||
    offset < 0 ||
    typeof asOfMs !== "number" ||
    !Number.isFinite(new Date(asOfMs).getTime())
  ) {
    throw validation([], "Invalid cursor");
  }
  return { offset, asOf: new Date(asOfMs) };
}

/**
 * The sources as of `at`: one row per (`source_name`, `source_id`) with its last event, the last
 * change (not a `resync`), and, when the index is observed, the chunks it holds live for its
 * current version. A source only the index names (chunks written with no read of it) is a row too.
 * Sorted: deleted with live chunks, index behind, then the newest change.
 */
function sourcesQuery(
  chain: LedgerContext,
  from: string,
  at: string,
  hasIndex: boolean,
): SQL {
  const chunks = hasIndex
    ? chunkEvents(chain, { upTo: at })
    : sql`select null::text as index_name, null::text as chunk_id, null::text as op, null::timestamptz as observed_at,
                 null::bigint as seq, null::int as pos, null::text as origin, null::text as source_id,
                 null::text as source_version, null::text as source_hash where false`;
  return sql`
    with src as materialized (
      select e.* from (${sourceEvents(chain)}) e
      where e.kind = 'document' and e.observed_at < ${at}::timestamptz),
    -- The chunks live at the instant: the last event of each chunk before it, if not a delete.
    cl as materialized (
      select distinct on (c.index_name, c.chunk_id) c.*
      from (${chunks}) c
      order by c.index_name, c.chunk_id, c.observed_at desc, c.seq desc, c.pos desc),
    -- Sources only the index knows: chunks written directly, with no read of their source. The
    -- keys are those of the index coverage (the chunk span, else the write). One event per
    -- (index, source, version, hash), at the first write of that version.
    direct as materialized (
      select c.seq, 0 as pos, 'pipeline'::text as origin, c.index_name as source_name,
             c.source_id, 'document'::text as kind, 'update'::text as op,
             c.source_version as version, c.source_hash,
             case when c.source_hash is null then 'versions-only' else 'content-hashes' end as level,
             c.observed_at, null::timestamptz as since, null::float8 as poll_interval_s,
             false as resync
      from (select distinct on (c.index_name, c.source_id, c.source_version, c.source_hash) c.*
            from cl c
            where c.op <> 'delete' and c.source_id is not null
              and not exists (select 1 from src x where x.source_id = c.source_id)
            order by c.index_name, c.source_id, c.source_version, c.source_hash,
                     c.observed_at, c.seq, c.pos) c),
    ev as materialized (
      -- chg: the event changed something: a pipeline read does when its version or hash differs
      -- from the read before it (it reads on every run).
      select e.*,
             ((e.version, e.source_hash, e.op = 'delete') is distinct from
                 (lag(e.version) over w, lag(e.source_hash) over w, lag(e.op = 'delete') over w)) as chg
      from (select * from src union all select * from direct) e
      window w as (partition by e.source_name, e.source_id order by e.observed_at, e.seq)),
    -- The last event of each source with its first read, its last change and whether it changed in
    -- the range: window aggregates over the events, then the newest event of each source.
    last as materialized (
      select distinct on (e.source_name, e.source_id) e.source_name, e.source_id, e.op, e.version,
             e.source_hash, e.level, e.origin, e.first_obs, e.last_changed, e.changed
      from (select ev.*, min(ev.observed_at) over p as first_obs,
                   max(ev.observed_at) filter (where not ev.resync and ev.chg) over p as last_changed,
                   coalesce(bool_or(not ev.resync and ev.chg and ev.observed_at >= ${from}::timestamptz) over p, false)
                     as changed
            from ev window p as (partition by ev.source_name, ev.source_id)) e
      order by e.source_name, e.source_id, e.observed_at desc, e.seq desc),
    -- One group per source id: the sources named by it (lasts) and the facts of its live chunks.
    -- Joining the two CTEs on the source id is planned as a nested loop over CTE scans (both are
    -- estimated at one row), quadratic in the sources; grouping the union of both is linear.
    grp as materialized (
      select x.source_id,
             count(*) filter (where x.tag = 'C')::int as chunks,
             array_agg(distinct x.hash) filter (where x.tag = 'C' and x.hash is not null) as hashes,
             coalesce(bool_or(x.hash is null) filter (where x.tag = 'C'), false) as any_null,
             -- Chunks only the pipeline wrote: it emits no delete for a chunk a re-ingestion
             -- replaced, so "up to date" is the newest write against the version read.
             bool_and(x.origin = 'pipeline') filter (where x.tag = 'C') as all_pipeline,
             (array_agg(x.hash order by x.observed_at desc, x.seq desc)
                filter (where x.tag = 'C'))[1] as newest_hash,
             (array_agg(x.version order by x.observed_at desc, x.seq desc)
                filter (where x.tag = 'C'))[1] as newest_version,
             jsonb_agg(jsonb_build_object('h', x.hash, 'v', x.version)) filter (where x.tag = 'C') as live,
             jsonb_agg(x.src_row) filter (where x.tag = 'L') as lasts
      from (select 'C'::text as tag, ci.source_id, ci.source_hash as hash,
                   ci.source_version as version, ci.origin, ci.observed_at, ci.seq, null::jsonb as src_row
            from cl ci
            where ci.op <> 'delete' and ci.source_id is not null
            union all
            select 'L', l.source_id, null, null, null, null, null, to_jsonb(l) from last l) x
      group by x.source_id),
    s as (
      select l.source_name, l.source_id, l.op, l.version, l.source_hash as hash, l.level,
             l.first_obs, l.last_changed, l.changed,
             -- The chunks of the version the source has now: the live chunks with the same hash, else
             -- the same version (all of them when neither is known). The index still holds an older
             -- version of a source it is behind on, so then those are the chunks it has.
             case when l.op = 'delete' then v.chunks
                  else coalesce(u.n, v.chunks) end as chunks,
             (l.op = 'delete' and v.chunks > 0) as deleted_indexed,
             case when l.op = 'delete' then v.chunks = 0
                  when not ${hasIndex}::boolean then null
                  when l.origin = 'pipeline' and coalesce(v.all_pipeline, false) then
                    case when v.chunks = 0 then false
                         when l.source_hash is not null and v.newest_hash is not null
                           then v.newest_hash = l.source_hash
                         when l.version is not null and l.version <> 'unversioned'
                              and v.newest_version is not null
                              and v.newest_version <> 'unversioned'
                           then v.newest_version = l.version
                         else null end
                  when l.source_hash is null then null
                  when v.chunks = 0 then false
                  when v.any_null then null
                  else v.hashes = array[l.source_hash] end as up_to_date,
             case when l.op = 'delete' or not ${hasIndex}::boolean then null
                  when l.origin = 'pipeline' and coalesce(v.all_pipeline, false) then
                    case when v.chunks = 0 then null
                         when (l.source_hash is not null and v.newest_hash is not null)
                              or (l.version is not null and l.version <> 'unversioned'
                                  and v.newest_version is not null
                                  and v.newest_version <> 'unversioned') then null
                         else 'pipeline_no_hash' end
                  when l.source_hash is null then 'source_n1'
                  when v.any_null then 'index_no_hash' end as unknown_why
      from grp v
      cross join lateral jsonb_to_recordset(v.lasts) as l(
        source_name text, source_id text, op text, version text, source_hash text, level text,
        origin text, first_obs timestamptz, last_changed timestamptz, changed boolean)
      cross join lateral (
        select nullif(count(*), 0)::int as n
        from jsonb_to_recordset(v.live) as c(h text, v text)
        where case when l.source_hash is not null and c.h is not null
                     then c.h = l.source_hash
                   when l.version is not null and l.version <> 'unversioned'
                        and c.v is not null and c.v <> 'unversioned'
                     then c.v = l.version
                   else true end) u),
    ranked as materialized (
      select s.*, row_number() over (
        order by case when s.deleted_indexed then 0 when s.up_to_date is false and s.op <> 'delete'
                      then 1 else 2 end,
                 s.last_changed desc nulls last, s.first_obs desc, s.source_name, s.source_id)::int
        as rn
      from s)`;
}

const NEEDS_N2_UP_TO_DATE =
  "Needs a hash of the source: a version alone (an ETag or mtime) cannot be compared with the content the index has.";

const NO_HASH_UP_TO_DATE =
  "The ingestion sent neither a source hash nor an explicit source version: the chunks and the source carry nothing to compare.";
const HASH_UNLOCK =
  "ctxflow.source_hash on the source reads and the chunks of the ingestion, or an explicit source version (CTXFLOW_SOURCE_VERSION)";

const INDEX_NO_HASH =
  "Needs ctxflow.source_hash on the chunks: the chunks of this source carry no hash to compare with the source.";

/** "Index up to date" of a row: n/a without S9, n/a when a hash is missing on either side, else the answer. */
function upToDateFigure(
  upToDate: boolean | null,
  why: "source_n1" | "index_no_hash" | "pipeline_no_hash" | null,
  noIndex: Why | null,
): Figure<boolean> {
  if (noIndex !== null) return na<boolean>(noIndex);
  if (upToDate !== null) return available(upToDate);
  if (why === "pipeline_no_hash") {
    return unavailable<boolean>(
      NO_HASH_UP_TO_DATE,
      HASH_UNLOCK,
      OBSERVER_DOCS["source-reads"],
    );
  }
  if (why === "index_no_hash") {
    return unavailable<boolean>(
      INDEX_NO_HASH,
      CONTENT_HASHES_UNLOCK,
      OBSERVER_DOCS["index-writes"],
    );
  }
  return unavailable<boolean>(
    NEEDS_N2_UP_TO_DATE,
    CONTENT_HASHES_UNLOCK,
    OBSERVER_DOCS["source-reads"],
  );
}

/**
 * Freshness of the sources of the environment `chain`: totals over all sources and one page of
 * rows (the cursor carries the position and the instant, so the pages of a list agree).
 */
export async function sourceFreshness(
  tx: Tx,
  chain: LedgerContext,
  query: SourcesQuery,
): Promise<SourceFreshness> {
  await withoutJit(tx);
  const present = await documentSignals(tx, chain);
  const cursor =
    query.cursor === undefined ? null : decodeSourcesCursor(query.cursor);
  const asOf = cursor?.asOf ?? new Date(query.to);
  const base = {
    environmentId: chain.environmentId,
    range: appliedRange(query.from, query.to),
    sort: "deleted_indexed_first" as const,
  };
  const noSource = missingSignals(["source-reads"], present);
  if (noSource !== null) {
    return {
      ...base,
      totals: {
        observed: na<number>(noSource),
        changedInRange: na<number>(noSource),
        deletedStillIndexed: na<number>(noSource),
        indexBehind: na<number>(noSource),
      },
      items: [],
      nextCursor: null,
    };
  }
  const noIndex = missingSignals(["index-writes"], present);
  const hasIndex = noIndex === null;
  const cte = sourcesQuery(chain, query.from, asOf.toISOString(), hasIndex);
  const offset = cursor?.offset ?? 0;
  // One statement: the totals and the page read the same materialized `ranked`.
  const parts = await dbOf(tx).execute(sql`${cte}
    select 'totals' as part, to_jsonb(t) as body from (
      select count(*)::int as observed, (count(*) filter (where changed))::int as changed,
             (count(*) filter (where deleted_indexed))::int as deleted_indexed,
             (count(*) filter (where up_to_date is false and op <> 'delete'))::int as behind
      from ranked) t
    union all
    select 'row', to_jsonb(r) from (
      select rn, source_name, source_id, version, hash, level, op,
             ${iso("last_changed")} as last_changed_at, ${iso("first_obs")} as first_observed_at,
             chunks, up_to_date, unknown_why, deleted_indexed
      from ranked where rn > ${offset} order by rn limit ${query.limit + 1}) r`);
  const totals = parts
    .filter((r) => r["part"] === "totals")
    .map((r) => totalsRow.parse(r["body"]))[0];
  const pageRows = parts
    .filter((r) => r["part"] === "row")
    .map((r) => sourceRow.parse(r["body"]))
    .sort((x, y) => x.rn - y.rn);
  const page = pageRows.slice(0, query.limit);
  // Display facts: the number of the version the observer last read, in the series the ingestion read.
  const series = await sourceVersions(
    tx,
    chain,
    page.map((r) => r.source_id),
    "document",
  );
  const titles = await sourceTitles(
    tx,
    chain,
    page.map((r) => r.source_id),
  );
  const items: SourceRow[] = page.map((r) => ({
    sourceName: r.source_name,
    sourceId: r.source_id,
    sourceTitle: titles.get(r.source_id) ?? null,
    version: r.version,
    versionFacts: versionFactsOf(
      series.get(r.source_id),
      versionKey(r.version, r.hash),
    ),
    hash: r.hash,
    level: r.level,
    op: r.op,
    lastChangedAt: r.last_changed_at,
    firstObservedAt: r.first_observed_at,
    liveChunks: noIndex === null ? available(r.chunks) : na<number>(noIndex),
    indexUpToDate: upToDateFigure(r.up_to_date, r.unknown_why, noIndex),
    deletedStillIndexed:
      noIndex !== null ? na<boolean>(noIndex) : available(r.deleted_indexed),
  }));
  const last = page.at(-1);
  const indexTotal = (value: number): Figure<number> =>
    noIndex === null ? available(value) : na<number>(noIndex);
  return {
    ...base,
    totals: {
      observed: available(totals?.observed ?? 0),
      changedInRange: available(totals?.changed ?? 0),
      deletedStillIndexed: indexTotal(totals?.deleted_indexed ?? 0),
      indexBehind: indexTotal(totals?.behind ?? 0),
    },
    items,
    nextCursor:
      pageRows.length > query.limit && last !== undefined
        ? Buffer.from(JSON.stringify([last.rn, asOf.getTime()])).toString(
            "base64url",
          )
        : null,
  };
}

/** Where an offset-paged read starts: the offset and instant of its cursor, else 0 and now. */
function offsetPosition(cursor: string | undefined): {
  offset: number;
  asOf: Date;
} {
  const decoded = cursor === undefined ? null : decodeSourcesCursor(cursor);
  return { offset: decoded?.offset ?? 0, asOf: decoded?.asOf ?? new Date() };
}

/** Cursor of the next offset page when the query fetched more than `limit` rows; else null. */
function nextOffsetCursor(
  fetched: number,
  limit: number,
  offset: number,
  asOf: Date,
): string | null {
  return fetched > limit
    ? Buffer.from(JSON.stringify([offset + limit, asOf.getTime()])).toString(
        "base64url",
      )
    : null;
}

const recordSourceRow = z.object({
  data_source: z.string(),
  records: z.number().int(),
  written: z.number().int(),
});

/**
 * The records read in the turns of the range, grouped by the declared `ctxflow.data.source`, with
 * the distinct records of each. Only `record` items count. Ids and counts, never rows.
 * Paged by offset in the order `records desc, data_source`; the cursor carries the instant, so the pages of a list agree.
 *
 * Both counts are windowed: the range, at most the 30 days before its end; no `from` is
 * the oldest day of that window, no `to` the instant of the cursor. The two counts are not on the
 * same clock: `records` is the records the tool spans received in the window returned (their
 * `received_at`), `written` the records written in it (the end of the `data-write` span, else its
 * start, else its `received_at`, which also covers an ETL job outside any turn).
 */
export async function recordsRead(
  tx: Tx,
  chain: LedgerContext,
  query: RecordsQuery,
): Promise<RecordsRead> {
  const { asOf, offset } = offsetPosition(query.cursor);
  const toMs = Date.parse(query.to);
  const floorMs = toMs - MAX_WINDOW_MS;
  const fromMs = Math.max(Date.parse(query.from), floorMs);
  const from = new Date(fromMs).toISOString();
  const to = new Date(toMs).toISOString();
  const defaulted = from !== new Date(query.from).toISOString();
  const rows = (
    await dbOf(tx).execute(sql`
      with reads as (
        select nullif(d.declared ->> 'ctxflow.data.source', '') as data_source,
               count(distinct d.item_ref)::int as records
        from span
        join span_document d on d.span_id = span.id
        where ${sql.join(spanWindowFilters(chain, { from, to }), sql` and `)}
          and span.received_at <= ${asOf.toISOString()}::timestamptz
          and (span.tool_name is not null or span.tool_kind is not null)
          and ${latestSpan("span", chain)}
          and d.kind = 'record'
          and nullif(d.declared ->> 'ctxflow.data.source', '') is not null
        group by 1
      ), writes as (
        select se.data_source as data_source,
               count(distinct se.source_id)::int as written
        from (${recordWrites(chain)}) se
        where se.observed_at >= ${from}::timestamptz and se.observed_at < ${to}::timestamptz
          and se.observed_at <= ${asOf.toISOString()}::timestamptz
        group by 1
      )
      select coalesce(r.data_source, w.data_source) as data_source,
             coalesce(r.records, 0) as records, coalesce(w.written, 0) as written
      from reads r full join writes w on w.data_source = r.data_source
      order by records desc, written desc, data_source
      offset ${offset} limit ${query.limit + 1}`)
  ).map((r) => recordSourceRow.parse(r));
  const page = rows.slice(0, query.limit);
  return {
    environmentId: chain.environmentId,
    range: appliedRange(from, to, defaulted),
    items: page.map((r) => ({
      dataSource: r.data_source,
      records: r.records,
      written: r.written,
    })),
    nextCursor: nextOffsetCursor(rows.length, query.limit, offset, asOf),
  };
}

const recordVersionSql = z.object({
  source_id: z.string(),
  data_source: z.string().nullable(),
  record_id: z.string().nullable(),
  last_read_at: z.string().nullable(),
  reads: z.number().int(),
  last_version: z.string().nullable(),
  last_written_at: z.string().nullable(),
  writer: z.string().nullable(),
  writes: z.number().int(),
});

/**
 * The records of a window one by one: the latest read, the latest written version, its
 * writer and time, also for the writes outside any turn (an ETL job) and for a record written and
 * never read. Reads are `record` context items of the turns of the window; writes are the
 * `record` source events observed in it. Latest activity first, paged by offset at one instant.
 *
 * A record is its data source and its `source_id` (`<source>/<id>`): the source is the declared
 * `ctxflow.data.source` on both sides (the event column and the item's C1), never cut out of the
 * ref, so a `/` in the source or the id gives one row per source. The id comes from the event, or
 * from the item ref without its `<source>/` prefix.
 */
export async function recordVersions(
  tx: Tx,
  chain: LedgerContext,
  query: RecordVersionsQuery,
): Promise<RecordVersionsPage> {
  const { asOf, offset } = offsetPosition(query.cursor);
  const from = new Date(query.from).toISOString();
  const to = new Date(query.to).toISOString();
  const source = query.source ?? null;
  const rows = (
    await dbOf(tx).execute(sql`
      with reads as (
        select d.item_ref as source_id, nullif(d.declared ->> 'ctxflow.data.source', '') as data_source,
               max(span.started_at) as last_read_at,
               count(distinct (span.trace_id, span.span_id, d.rank))::int as reads
        from span
        join span_document d on d.span_id = span.id
        where ${sql.join(spanWindowFilters(chain, { from, to }), sql` and `)}
          and span.received_at <= ${asOf.toISOString()}::timestamptz
          and (span.tool_name is not null or span.tool_kind is not null)
          and ${latestSpan("span", chain)}
          and d.kind = 'record'
          and (${source}::text is null or d.declared ->> 'ctxflow.data.source' = ${source}::text)
        group by 1, 2
      ), writes as (
        select distinct on (se.source_id, se.data_source)
               se.source_id, se.data_source, se.record_id, se.version as last_version,
               se.observed_at as last_written_at, se.source_name as writer,
               (count(*) over (partition by se.source_id, se.data_source))::int as writes
        from (${recordWrites(chain)}) se
        where se.observed_at >= ${from}::timestamptz and se.observed_at < ${to}::timestamptz
          and se.observed_at <= ${asOf.toISOString()}::timestamptz
          and (${source}::text is null or se.data_source = ${source}::text)
        order by se.source_id, se.data_source, se.observed_at desc, se.seq desc
      )
      select coalesce(r.source_id, w.source_id) as source_id,
             coalesce(r.data_source, w.data_source) as data_source,
             coalesce(w.record_id,
               case when r.data_source is not null and starts_with(r.source_id, r.data_source || '/')
                    then substr(r.source_id, length(r.data_source) + 2) end) as record_id,
             r.last_read_at::text as last_read_at, coalesce(r.reads, 0) as reads,
             w.last_version, w.last_written_at::text as last_written_at, w.writer,
             coalesce(w.writes, 0) as writes
      from reads r full join writes w
        on w.source_id = r.source_id and w.data_source is not distinct from r.data_source
      order by greatest(r.last_read_at, w.last_written_at) desc, 1, 2
      offset ${offset} limit ${query.limit + 1}`)
  ).map((r) => recordVersionSql.parse(r));
  const page = rows.slice(0, query.limit);
  const iso = (t: string | null): string | null =>
    t === null ? null : new Date(t).toISOString();
  return {
    window: { from, to },
    items: page.map((r) => ({
      sourceId: r.source_id,
      source: r.data_source ?? "",
      id: r.record_id ?? r.source_id,
      lastReadAt: iso(r.last_read_at),
      reads: r.reads,
      lastWrittenVersion: r.last_version,
      lastWrittenAt: iso(r.last_written_at),
      writer: r.writer,
      writes: r.writes,
    })),
    nextCursor: nextOffsetCursor(rows.length, query.limit, offset, asOf),
  };
}
