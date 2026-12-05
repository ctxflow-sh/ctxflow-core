/**
 * Data views of an environment (M13 T2): index health and source freshness, computed at read time
 * from the observer events (`index_event`, `source_event`, signals S9 and S10) with the views of
 * migrations 0030 (`chunk_interval`) and 0034 (`source_change_lag`). A figure whose signal is
 * missing is `unavailable` with the signal that unlocks it, never 0. Pure functions of the
 * database: the caller opens the tenant transaction (`withTenant`, with the project).
 *
 * Time rules (proposal 3): "now" figures are computed at `to`, or at the query time without one.
 * An event is inside the range when `from <= observed_at < to`. A chunk is live at T when its
 * last event before T is not a delete.
 */
import { sql, type SQL } from "drizzle-orm";
import { z } from "zod";
import type { SignalId } from "#shared/capabilities";
import { MAX_WINDOW_MS } from "#shared/call-operations";
import {
  N2_UNLOCK,
  OBSERVER_DOCS,
  appliedRange,
  available,
  partial,
  ratioOf,
  unavailable,
  type DailyChange,
  type DailyChanges,
  type DataViewQuery,
  type Figure,
  type IdMode,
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
import { presentSignals } from "./metrics";
import { withoutJit } from "./lineage";
import { sourceTitles, sourceVersions, versionFactsOf } from "./display-facts";
import type { LedgerContext } from "../ledger";
import type { TenantTx } from "../utils/tenant";

const DAY_MS = 86_400_000;
/** The series of changes per day shows the last 30 days when the query has no range. */
const DEFAULT_SERIES_DAYS = 30;
/** Longest series the page draws (one bar per day). */
const MAX_SERIES_DAYS = 366;

/** The chain key of an observer table or view, as a filter on `alias`. */
export function chainFilter(alias: string, chain: LedgerContext): SQL {
  const a = sql.raw(alias);
  return sql`${a}.tenant_id = ${chain.tenantId} and ${a}.project_id = ${chain.projectId} and ${a}.environment_id = ${chain.environmentId}`;
}

/** The chain key of an event table or view; the pipeline's events win over the observer's (ADR-013). */
function eventFilter(alias: string, chain: LedgerContext): SQL {
  const a = sql.raw(alias);
  return sql`${chainFilter(alias, chain)} and (${a}.origin = 'pipeline' or not (select env_has_pipeline(${chain.tenantId}, ${chain.projectId}, ${chain.environmentId})))`;
}

/** `timestamptz` column as an ISO 8601 UTC string (microseconds kept). */
function iso(column: string): SQL {
  return sql`to_char(${sql.raw(column)} at time zone 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.US"Z"')`;
}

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
    docsPath: first === "S9" || first === "S10" ? OBSERVER_DOCS[first] : null,
  };
}

const eventKindsRow = z.object({
  has_document: z.boolean(),
  has_record: z.boolean(),
});

/**
 * The signals of the environment as the document views read them. S10 has no type, but a
 * `record` event gives it too: the sources and the lag are about documents, so S10 counts here
 * only when a `document` event exists, or when S10 is there and no `record` event is (the same
 * rule as `has_s10` for a document item in SQL, 6-1 T14).
 */
async function documentSignals(
  tx: TenantTx,
  chain: LedgerContext,
): Promise<Set<SignalId>> {
  const present = await presentSignals(tx, chain);
  const [row] = (
    await tx.execute(sql`
      select exists (select 1 from source_event e where ${chainFilter("e", chain)} and e.kind = 'document') as has_document,
             exists (select 1 from source_event e where ${chainFilter("e", chain)} and e.kind = 'record') as has_record`)
  ).map((r) => eventKindsRow.parse(r));
  if (row === undefined) return present;
  if (row.has_document || (present.has("S10") && !row.has_record)) {
    present.add("S10");
  } else {
    present.delete("S10");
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
  level: z.enum(["N1", "N2"]),
  live: count,
  covered: count,
});

/** C1 coverage of the chunks live at `at`, per index and in total (M1). */
async function readCoverage(
  tx: TenantTx,
  chain: LedgerContext,
  at: string,
): Promise<IndexHealth["coverage"]> {
  const rows = await tx.execute(sql`
    select ci.index_name, min(ci.level) as level, count(*)::int as live,
           (count(*) filter (where nullif(ci.source_id, '') is not null
                               and nullif(ci.source_version, '') is not null))::int as covered
    from chunk_interval ci
    where ${eventFilter("ci", chain)} and not ci.deleted
      and ci.valid_from < ${at}::timestamptz
      and (ci.valid_to is null or ci.valid_to >= ${at}::timestamptz)
    group by ci.index_name order by ci.index_name`);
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

const NO_REINGEST =
  "No re-ingestion of an unchanged version in this period: there is nothing to compare.";
const N1_STABILITY =
  "Without text hashes a text change with the same version cannot be told apart. The figure can be too high.";

const stabilityRow = z.object({
  mode: z.enum(["default", "deterministic", "unknown"]),
  total: count,
  kept: count,
  n1: z.boolean(),
});

/**
 * M2. The observer diffs snapshots, so a chunk that keeps its `chunk_id` through a re-ingestion
 * emits no event (or an `update` when its content changed): only the chunks whose id changes
 * show up, as a `delete` and an `insert`. Those pairs only DETECT the re-ingested group: a
 * `delete` and an `insert` (at or after it, within two polls) of the same index, `source_id`,
 * `source_version` and `text_hash`; the delete takes its C1 and hash from the previous event of
 * its chunk. For each group (and `id_mode` of the insert), with `t0` the first paired delete and
 * `t1` the last paired insert: the denominator is the chunks of that source version live just
 * before `t0`; the numerator is those still live after `t1` with the same `chunk_id` and the same
 * C1 and `text_hash` (no event, or an `update` that kept them: the observer's `update` carries the full C1 and hash of the chunk, so a cleared value is a change). Only chunks of the group's `id_mode` count. `resync` baselines are not
 * ingestions. At N1 there is no hash: the pair is matched on the version alone (`partial`).
 */
async function readIdStability(
  tx: TenantTx,
  chain: LedgerContext,
  from: string | null,
  to: string,
): Promise<IdStabilityRow[]> {
  const rows = await tx.execute(sql`
    with dels as (
      select d.index_name, d.observed_at, d.poll_interval_s, d.level,
             coalesce(d.source_id, p.source_id) as sid,
             coalesce(d.source_version, p.source_version) as sver,
             coalesce(d.text_hash, p.text_hash) as thash
      from index_event d
      left join lateral (
        select q.source_id, q.source_version, q.text_hash from index_event q
        where ${eventFilter("q", chain)} and q.index_name = d.index_name
          and q.chunk_id = d.chunk_id and (q.observed_at, q.id) < (d.observed_at, d.id)
        order by q.observed_at desc, q.id desc limit 1) p on true
      where ${eventFilter("d", chain)} and d.op = 'delete' and not d.resync
        and d.observed_at < ${to}::timestamptz
        and (${from}::timestamptz is null or d.observed_at >= ${from}::timestamptz)),
    grp as (
      select d.index_name, d.sid, d.sver,
             case when i.id_mode in ('default', 'deterministic') then i.id_mode
                  else 'unknown' end as mode,
             min(d.observed_at) as t0, max(i.observed_at) as t1,
             bool_or(d.level = 'N1' or i.level = 'N1') as n1
      from dels d
      join lateral (
        select e.observed_at, e.level, e.id_mode from index_event e
        where ${eventFilter("e", chain)} and e.op = 'insert' and not e.resync
          and e.source_id = d.sid and e.source_version = d.sver
          and e.index_name = d.index_name and e.text_hash is not distinct from d.thash
          and e.observed_at >= d.observed_at
          and e.observed_at <= d.observed_at + make_interval(secs => 2 * coalesce(d.poll_interval_s, 0))
          and e.observed_at < ${to}::timestamptz) i on true
      group by 1, 2, 3, 4),
    kept as (
      select g.mode, g.n1,
             (a.op <> 'delete' and a.source_id is not distinct from b.source_id
              and a.source_version is not distinct from b.source_version
              and a.text_hash is not distinct from b.text_hash) as kept
      from grp g
      cross join lateral (
        select distinct e.chunk_id from index_event e
        where ${eventFilter("e", chain)} and e.index_name = g.index_name
          and e.source_id = g.sid and e.source_version = g.sver
          and e.observed_at < g.t0) c
      cross join lateral (
        select q.op, q.source_id, q.source_version, q.text_hash, q.id_mode from index_event q
        where ${eventFilter("q", chain)} and q.index_name = g.index_name
          and q.chunk_id = c.chunk_id and q.observed_at < g.t0
        order by q.observed_at desc, q.id desc limit 1) b
      cross join lateral (
        select q.op, q.source_id, q.source_version, q.text_hash from index_event q
        where ${eventFilter("q", chain)} and q.index_name = g.index_name
          and q.chunk_id = c.chunk_id and q.observed_at <= g.t1
        order by q.observed_at desc, q.id desc limit 1) a
      where b.op <> 'delete' and b.source_id = g.sid and b.source_version = g.sver
        and case when b.id_mode in ('default', 'deterministic') then b.id_mode
                 else 'unknown' end = g.mode)
    select mode, count(*)::int as total, (count(*) filter (where kept))::int as kept,
           bool_or(n1) as n1
    from kept group by mode`);
  const byMode = new Map(
    rows.map((r) => {
      const row = stabilityRow.parse(r);
      return [row.mode, row] as const;
    }),
  );
  const modes: IdMode[] = ["default", "deterministic"];
  if (byMode.has("unknown")) modes.push("unknown");
  return modes.map((idMode) => {
    const row = byMode.get(idMode);
    if (row === undefined) {
      return { idMode, stability: unavailable<Ratio>(NO_REINGEST, null) };
    }
    const ratio = ratioOf(row.kept, row.total);
    return {
      idMode,
      stability: row.n1
        ? partial(ratio, N1_STABILITY, N2_UNLOCK, OBSERVER_DOCS.S9)
        : available(ratio),
    };
  });
}

const dailyRow = z.object({
  day: z.string(),
  inserts: count,
  updates: count,
  deletes: count,
  baselines: count,
});

/** The window of the daily series: the query's range, else the last 30 days (capped at 366). */
function seriesWindow(
  query: DataViewQuery,
  now: Date,
): { from: Date; to: Date; defaulted: boolean; capped: boolean } {
  const tomorrow = new Date(Math.floor(now.getTime() / DAY_MS + 1) * DAY_MS);
  const to = query.to === undefined ? tomorrow : new Date(query.to);
  let from =
    query.from === undefined
      ? new Date(to.getTime() - DEFAULT_SERIES_DAYS * DAY_MS)
      : new Date(query.from);
  const earliest = new Date(to.getTime() - MAX_SERIES_DAYS * DAY_MS);
  const capped = from < earliest;
  if (capped) from = earliest;
  const defaulted =
    query.from === undefined || query.to === undefined || capped;
  return { from, to, defaulted, capped };
}

/** Inserts, updates and deletes per UTC day over the series window; `resync` events apart. */
async function readDaily(
  tx: TenantTx,
  chain: LedgerContext,
  query: DataViewQuery,
  now: Date,
): Promise<Figure<DailyChanges>> {
  const win = seriesWindow(query, now);
  const rows = await tx.execute(sql`
    -- A pipeline write is stored as an insert: it is an update when the chunk had an event before.
    with d as (
      select e.observed_at,
             case when e.origin = 'pipeline' and e.op = 'insert' and exists (
                    select 1 from index_event p
                    where ${eventFilter("p", chain)} and p.index_name = e.index_name
                      and p.chunk_id = e.chunk_id and (p.observed_at, p.id) < (e.observed_at, e.id))
                  then 'update' else e.op end as op,
             e.resync
      from index_event e
      where ${eventFilter("e", chain)}
        and e.observed_at >= ${win.from.toISOString()}::timestamptz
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
  let label: string | undefined;
  if (win.capped) label = `Last ${MAX_SERIES_DAYS} days (the series is capped)`;
  else if (query.from === undefined && query.to === undefined) {
    label = `Last ${DEFAULT_SERIES_DAYS} days (default for this series)`;
  }
  return available({
    range: appliedRange(
      win.from.toISOString(),
      win.to.toISOString(),
      win.defaulted,
      label,
    ),
    total: days.reduce((n, d) => n + d.total, 0),
    peak: Math.max(...days.map((d) => d.total)),
    days,
  });
}

const lagRow = z.object({
  measured: count,
  pending: count,
  unmeasurable: count,
  median_s: z.number().nullable(),
  p95_s: z.number().nullable(),
  max_s: z.number().nullable(),
  oldest_pending_s: z.number().nullable(),
  uncertainty_s: z.number().nullable(),
});

const PIPELINE_LAG =
  "Not measured from the pipeline: it reads a source when it runs, not when the source changed, so a lag would only show the run time. Never approximated.";

/** True when the environment has pipeline events: they win over the observer's (ADR-013). */
async function pipelineWins(
  tx: TenantTx,
  chain: LedgerContext,
): Promise<boolean> {
  const [row] = await tx.execute<{ wins: boolean }>(
    sql`select env_has_pipeline(${chain.tenantId}, ${chain.projectId}, ${chain.environmentId}) as wins`,
  );
  return row?.wins === true;
}

/**
 * Lag source to index of the source changes in the range (view `source_change_lag`): median, p95
 * (linear interpolation between the measured lags), max, how many were measured, how many are
 * still pending, and the largest uncertainty. A change at N1 is not measured and never
 * approximated.
 */
async function readLag(
  tx: TenantTx,
  chain: LedgerContext,
  from: string | null,
  to: string,
): Promise<Figure<LagStats>> {
  if (await pipelineWins(tx, chain)) return unavailable(PIPELINE_LAG, null);
  const [row] = (
    await tx.execute(sql`
    -- Materialized: inlined, the view would run its probes again for every aggregate.
    with l as materialized (
      select * from source_change_lag l
      where ${chainFilter("l", chain)} and l.changed_at < ${to}::timestamptz
        and (${from}::timestamptz is null or l.changed_at >= ${from}::timestamptz))
    select
      (count(*) filter (where measurable and matched_at is not null
                          and matched_at < ${to}::timestamptz))::int as measured,
      (count(*) filter (where measurable and (matched_at is null
                          or matched_at >= ${to}::timestamptz)))::int as pending,
      (count(*) filter (where not measurable))::int as unmeasurable,
      (percentile_cont(0.5) within group (order by lag_s)
         filter (where measurable and matched_at < ${to}::timestamptz))::float8 as median_s,
      (percentile_cont(0.95) within group (order by lag_s)
         filter (where measurable and matched_at < ${to}::timestamptz))::float8 as p95_s,
      (max(lag_s) filter (where measurable and matched_at < ${to}::timestamptz))::float8 as max_s,
      (extract(epoch from ${to}::timestamptz
         - min(changed_at) filter (where measurable and (matched_at is null
                                    or matched_at >= ${to}::timestamptz))))::float8
        as oldest_pending_s,
      (max(uncertainty_s) filter (where measurable and matched_at < ${to}::timestamptz))::float8
        as uncertainty_s
    from l`)
  ).map((r) => lagRow.parse(r));
  if (
    row === undefined ||
    row.measured + row.pending + row.unmeasurable === 0
  ) {
    return unavailable("No source change in this range.", null);
  }
  if (row.measured + row.pending === 0) {
    return unavailable(
      "Lag needs content hashes on both sides (the source read and the chunks declare ctxflow.source_hash): it is not measured without them, and it is not approximated.",
      N2_UNLOCK,
      OBSERVER_DOCS.S10,
    );
  }
  const stats: LagStats = {
    medianS: row.median_s,
    p95S: row.p95_s,
    maxS: row.max_s,
    measured: row.measured,
    pending: {
      count: row.pending,
      oldestAgeS: row.pending > 0 ? row.oldest_pending_s : null,
    },
    uncertaintyS: row.uncertainty_s ?? 0,
  };
  if (row.unmeasurable === 0) return available(stats);
  const changes = row.unmeasurable === 1 ? "change" : "changes";
  return partial(
    stats,
    `${row.unmeasurable} source ${changes} cannot be measured: lag needs content hashes on both sides.`,
    N2_UNLOCK,
    OBSERVER_DOCS.S10,
  );
}

/**
 * Health of the index of the environment `chain`: C1 coverage of the live chunks, ID stability,
 * changes per day and lag from the source, over `from` (inclusive) and `to` (exclusive).
 */
export async function indexHealth(
  tx: TenantTx,
  chain: LedgerContext,
  query: DataViewQuery,
): Promise<IndexHealth> {
  await withoutJit(tx);
  const present = await documentSignals(tx, chain);
  const now = new Date();
  const asOf = query.to === undefined ? now : new Date(query.to);
  const base = {
    environmentId: chain.environmentId,
    asOf: asOf.toISOString(),
    range: appliedRange(query.from ?? null, query.to ?? null),
  };
  const noIndex = missingSignals(["S9"], present);
  if (noIndex !== null) {
    return {
      ...base,
      coverage: { indexes: [], total: na<Ratio>(noIndex) },
      idStability: na<IdStabilityRow[]>(noIndex),
      daily: na<DailyChanges>(noIndex),
      lag: na<LagStats>(missingSignals(["S9", "S10"], present) ?? noIndex),
    };
  }
  const noSource = missingSignals(["S10"], present);
  const from = query.from ?? null;
  const to = asOf.toISOString();
  return {
    ...base,
    coverage: await readCoverage(tx, chain, to),
    idStability: available(await readIdStability(tx, chain, from, to)),
    daily: await readDaily(tx, chain, query, now),
    lag:
      noSource === null
        ? await readLag(tx, chain, from, to)
        : na<LagStats>(noSource),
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
  level: z.enum(["N1", "N2"]),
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
    throw createError({ statusCode: 400, statusMessage: "Invalid cursor" });
  }
  return { offset, asOf: new Date(asOfMs) };
}

/**
 * The sources as of `at`: one row per (`source_name`, `source_id`) with its last event, the last
 * change (not a `resync`), and, when the index is observed, the chunks it holds live (proposal 7).
 * Sorted: deleted with live chunks, index behind, then the newest change.
 */
function sourcesQuery(
  chain: LedgerContext,
  from: string | null,
  at: string,
  hasIndex: boolean,
): SQL {
  return sql`
    with ev as (
      -- chg: the event changed something. An observer event always did; a pipeline read does
      -- when its version or hash differs from the read before it (it reads on every run).
      select e.*,
             (e.origin <> 'pipeline'
              or (e.version, e.source_hash, e.op = 'delete') is distinct from
                 (lag(e.version) over w, lag(e.source_hash) over w, lag(e.op = 'delete') over w)) as chg
      from source_event e
      where ${eventFilter("e", chain)} and e.kind = 'document'
        and e.observed_at < ${at}::timestamptz
      window w as (partition by e.source_name, e.source_id order by e.observed_at, e.id)),
    last as (
      select distinct on (source_name, source_id) source_name, source_id, op, version,
             source_hash, level, origin
      from ev order by source_name, source_id, observed_at desc, id desc),
    agg as (
      select source_name, source_id, min(observed_at) as first_obs,
             max(observed_at) filter (where not resync and chg) as last_changed,
             coalesce(bool_or(not resync and chg and (${from}::timestamptz is null
                                              or observed_at >= ${from}::timestamptz)), false)
               as changed
      from ev group by source_name, source_id),
    live as (
      select ci.source_id, count(*)::int as chunks,
             array_agg(distinct ci.source_hash) filter (where ci.source_hash is not null) as hashes,
             coalesce(bool_or(ci.source_hash is null), false) as any_null,
             -- Chunks only the pipeline wrote: it emits no delete for a chunk a re-ingestion
             -- replaced, so "up to date" is the newest write against the version read.
             bool_and(ci.origin = 'pipeline') as all_pipeline,
             (array_agg(ci.source_hash order by ci.valid_from desc, ci.event_id desc))[1]
               as newest_hash,
             (array_agg(ci.source_version order by ci.valid_from desc, ci.event_id desc))[1]
               as newest_version
      from chunk_interval ci
      where ${hasIndex}::boolean and ${eventFilter("ci", chain)} and not ci.deleted
        and ci.source_id is not null
        and ci.valid_from < ${at}::timestamptz
        and (ci.valid_to is null or ci.valid_to >= ${at}::timestamptz)
      group by ci.source_id),
    s as (
      select l.source_name, l.source_id, l.op, l.version, l.source_hash as hash, l.level,
             a.first_obs, a.last_changed, a.changed,
             coalesce(v.chunks, 0) as chunks,
             (l.op = 'delete' and coalesce(v.chunks, 0) > 0) as deleted_indexed,
             case when l.op = 'delete' then coalesce(v.chunks, 0) = 0
                  when not ${hasIndex}::boolean then null
                  when l.origin = 'pipeline' and coalesce(v.all_pipeline, false) then
                    case when coalesce(v.chunks, 0) = 0 then false
                         when l.source_hash is not null and v.newest_hash is not null
                           then v.newest_hash = l.source_hash
                         when l.version is not null and l.version <> 'unversioned'
                              and v.newest_version is not null
                              and v.newest_version <> 'unversioned'
                           then v.newest_version = l.version
                         else null end
                  when l.source_hash is null then null
                  when coalesce(v.chunks, 0) = 0 then false
                  when v.any_null then null
                  else v.hashes = array[l.source_hash] end as up_to_date,
             case when l.op = 'delete' or not ${hasIndex}::boolean then null
                  when l.origin = 'pipeline' and coalesce(v.all_pipeline, false) then
                    case when coalesce(v.chunks, 0) = 0 then null
                         when (l.source_hash is not null and v.newest_hash is not null)
                              or (l.version is not null and l.version <> 'unversioned'
                                  and v.newest_version is not null
                                  and v.newest_version <> 'unversioned') then null
                         else 'pipeline_no_hash' end
                  when l.source_hash is null then 'source_n1'
                  when v.any_null then 'index_no_hash' end as unknown_why
      from last l
      join agg a using (source_name, source_id)
      left join live v on v.source_id = l.source_id),
    ranked as (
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
      OBSERVER_DOCS.S10,
    );
  }
  if (why === "index_no_hash") {
    return unavailable<boolean>(INDEX_NO_HASH, N2_UNLOCK, OBSERVER_DOCS.S9);
  }
  return unavailable<boolean>(
    NEEDS_N2_UP_TO_DATE,
    N2_UNLOCK,
    OBSERVER_DOCS.S10,
  );
}

/**
 * Freshness of the sources of the environment `chain`: totals over all sources and one page of
 * rows (the cursor carries the position and the instant, so the pages of a list agree).
 */
export async function sourceFreshness(
  tx: TenantTx,
  chain: LedgerContext,
  query: SourcesQuery,
): Promise<SourceFreshness> {
  await withoutJit(tx);
  const present = await documentSignals(tx, chain);
  const cursor =
    query.cursor === undefined ? null : decodeSourcesCursor(query.cursor);
  const asOf = cursor?.asOf ?? (query.to ? new Date(query.to) : new Date());
  const base = {
    environmentId: chain.environmentId,
    range: appliedRange(query.from ?? null, query.to ?? null),
    sort: "deleted_indexed_first" as const,
  };
  const noSource = missingSignals(["S10"], present);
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
  const noIndex = missingSignals(["S9"], present);
  const hasIndex = noIndex === null;
  const cte = sourcesQuery(
    chain,
    query.from ?? null,
    asOf.toISOString(),
    hasIndex,
  );
  const [totals] = (
    await tx.execute(sql`${cte}
      select count(*)::int as observed, (count(*) filter (where changed))::int as changed,
             (count(*) filter (where deleted_indexed))::int as deleted_indexed,
             (count(*) filter (where up_to_date is false and op <> 'delete'))::int as behind
      from ranked`)
  ).map((r) => totalsRow.parse(r));
  const offset = cursor?.offset ?? 0;
  const pageRows = (
    await tx.execute(sql`${cte}
      select rn, source_name, source_id, version, hash, level, op,
             ${iso("last_changed")} as last_changed_at, ${iso("first_obs")} as first_observed_at,
             chunks, up_to_date, unknown_why, deleted_indexed
      from ranked where rn > ${offset} order by rn limit ${query.limit + 1}`)
  ).map((r) => sourceRow.parse(r));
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
export function offsetPosition(cursor: string | undefined): {
  offset: number;
  asOf: Date;
} {
  const decoded = cursor === undefined ? null : decodeSourcesCursor(cursor);
  return { offset: decoded?.offset ?? 0, asOf: decoded?.asOf ?? new Date() };
}

/** Cursor of the next offset page when the query fetched more than `limit` rows; else null. */
export function nextOffsetCursor(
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
 * the distinct records of each (6-1, D13). Only `record` items count. Ids and counts, never rows.
 * Paged by offset in the order `records desc, data_source`; the cursor carries the instant, so the pages of a list agree.
 *
 * Both counts are windowed (S7, D18): the range, at most the 30 days before its end; no `from` is
 * the oldest day of that window, no `to` the instant of the cursor. The two counts are not on the
 * same clock: `records` is the records read in the turns of the window (the time of the turn,
 * `coalesce(started_at, ended_at, created_at)`), `written` the records written in it (the
 * `observed_at` of the write event, which also covers an ETL job outside any turn).
 */
export async function recordsRead(
  tx: TenantTx,
  chain: LedgerContext,
  query: RecordsQuery,
): Promise<RecordsRead> {
  const { asOf, offset } = offsetPosition(query.cursor);
  const occurred = sql`coalesce(t.started_at, t.ended_at, t.created_at)`;
  const toMs = query.to === undefined ? asOf.getTime() : Date.parse(query.to);
  const floorMs = toMs - MAX_WINDOW_MS;
  const fromMs =
    query.from !== undefined && Date.parse(query.from) > floorMs
      ? Date.parse(query.from)
      : floorMs;
  const from = new Date(fromMs).toISOString();
  const to = new Date(toMs).toISOString();
  const defaulted =
    query.from === undefined ||
    query.to === undefined ||
    from !== new Date(query.from).toISOString();
  const rows = (
    await tx.execute(sql`
      with reads as (
        select ci.declared_c1 ->> 'ctxflow.data.source' as data_source,
               count(distinct ci.item_ref)::int as records
        from context_item ci
        join tool_call tc on tc.id = ci.tool_call_id
        join turn t on t.id = tc.turn_id
        where ci.tenant_id = ${chain.tenantId} and ci.project_id = ${chain.projectId}
          and ci.environment_id = ${chain.environmentId} and ci.kind = 'record'
          and nullif(ci.declared_c1 ->> 'ctxflow.data.source', '') is not null
          and ci.created_at <= ${asOf.toISOString()}::timestamptz
          and ${occurred} >= ${from}::timestamptz and ${occurred} < ${to}::timestamptz
        group by 1
      ), writes as (
        select se.data_source as data_source,
               count(distinct se.source_id)::int as written
        from source_event se
        where se.tenant_id = ${chain.tenantId} and se.project_id = ${chain.projectId}
          and se.environment_id = ${chain.environmentId} and se.kind = 'record'
          and se.created_at <= ${asOf.toISOString()}::timestamptz
          and se.data_source is not null
          and se.observed_at >= ${from}::timestamptz and se.observed_at < ${to}::timestamptz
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
 * The records of a window one by one (6-2, AC8): the latest read, the latest written version, its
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
  tx: TenantTx,
  chain: LedgerContext,
  query: RecordVersionsQuery,
): Promise<RecordVersionsPage> {
  const { asOf, offset } = offsetPosition(query.cursor);
  const occurred = sql`coalesce(t.started_at, t.ended_at, t.created_at)`;
  const from = new Date(query.from).toISOString();
  const to = new Date(query.to).toISOString();
  const source = query.source ?? null;
  const rows = (
    await tx.execute(sql`
      with reads as (
        select ci.item_ref as source_id, ci.declared_c1 ->> 'ctxflow.data.source' as data_source,
               max(${occurred}) as last_read_at, count(*)::int as reads
        from context_item ci
        join tool_call tc on tc.id = ci.tool_call_id
        join turn t on t.id = tc.turn_id
        where ci.tenant_id = ${chain.tenantId} and ci.project_id = ${chain.projectId}
          and ci.environment_id = ${chain.environmentId} and ci.kind = 'record'
          and ci.created_at <= ${asOf.toISOString()}::timestamptz
          and ${occurred} >= ${from}::timestamptz and ${occurred} < ${to}::timestamptz
          and (${source}::text is null or ci.declared_c1 ->> 'ctxflow.data.source' = ${source}::text)
        group by 1, 2
      ), writes as (
        select distinct on (se.source_id, se.data_source)
               se.source_id, se.data_source, se.record_id, se.version as last_version,
               se.observed_at as last_written_at, se.source_name as writer,
               (count(*) over (partition by se.source_id, se.data_source))::int as writes
        from source_event se
        where se.tenant_id = ${chain.tenantId} and se.project_id = ${chain.projectId}
          and se.environment_id = ${chain.environmentId} and se.kind = 'record'
          and se.created_at <= ${asOf.toISOString()}::timestamptz
          and se.observed_at >= ${from}::timestamptz and se.observed_at < ${to}::timestamptz
          and (${source}::text is null or se.data_source = ${source}::text)
        order by se.source_id, se.data_source, se.observed_at desc, se.id desc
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
