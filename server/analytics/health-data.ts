/**
 * The data side of Health (annex B of 7-3): what the ledger received, the pipeline runs, the
 * artifacts and the chunk writes, over `from` (inclusive) and `to` (exclusive). Every figure reads
 * a table or view that already exists (`evidence_event`, `pipeline_run_list`, `step_omission`,
 * `artifact`, `artifact_version`, `index_event`, `api_key`); a figure whose signal is missing is
 * `unavailable` with the reason, never 0. Holds no content. Every query pins the chain key, the
 * subqueries too.
 *
 * Measured (2026-12-03, built server, `ctxflow_app`, one environment of 10 000 steps in 100 runs,
 * 29 800 edges and a ledger of 160 000 spans over 60 days; indexes as of 0069):
 *   `GET /api/environments/:id/health`  all time: 140-150 ms warm (230-260 ms the first call);
 *   range of 7 days: 70-80 ms. Under the 300 ms of annex B, so no index on `evidence_event.received_at`
 *   was added and `l` (last run per pipeline) reads the run list once, unbounded.
 *   Annex A lists: filters, search, groups and facets of `GET .../pipelines` 30-45 ms warm (100 ms
 *   the first call); the slowest statement of that run was 16.5 ms.
 */
import { and, desc, eq, isNotNull } from "drizzle-orm";
import { sql, type SQL } from "drizzle-orm";
import { z } from "zod";
import { SIGNAL_CATALOG } from "#shared/capabilities";
import {
  available,
  ratioOf,
  unavailable,
  type Figure,
} from "#shared/data-views";
import { DOCS, signalGuidePath } from "#shared/docs";
import {
  KPI_SPARK_DAYS,
  MAX_LAST_RUNS,
  type ArtifactsCreated,
  type ChunkWrites,
  type HealthData,
  type HealthQuery,
  type IngestReceived,
  type KeyLastRejection,
  type PipelineLastRun,
  type PipelineRunCounts,
  type RunDuration,
} from "#shared/health";
import { API_KEY_REJECTION_REASONS } from "#shared/tenancy";
import { apiKey } from "../db/schema";
import type { LedgerContext } from "../ledger";
import type { TenantTx } from "../utils/tenant";
import { withoutJit } from "./lineage";
import { chainSql, isInstrumented, ISO, stepNamesOf } from "./pipelines";

const DAY_MS = 86_400_000;

/** `column` within the range (`from` inclusive, `to` exclusive); `true` when there is none. */
function inRange(column: string, query: HealthQuery): SQL {
  const col = sql.raw(column);
  const parts: SQL[] = [
    ...(query.from === undefined
      ? []
      : [sql`${col} >= ${new Date(query.from).toISOString()}::timestamptz`]),
    ...(query.to === undefined
      ? []
      : [sql`${col} < ${new Date(query.to).toISOString()}::timestamptz`]),
  ];
  return parts.length === 0 ? sql`true` : sql.join(parts, sql` and `);
}

/** The UTC day `YYYY-MM-DD` of a time column. */
const dayOf = (column: string): SQL =>
  sql.raw(`to_char(${column} at time zone 'UTC', 'YYYY-MM-DD')`);

/** The UTC midnight of the day of `at`, in ms. */
const dayStart = (at: Date): number =>
  Date.UTC(at.getUTCFullYear(), at.getUTCMonth(), at.getUTCDate());

/**
 * The days of the series, oldest first: from the day the range starts to the day it ends (today when
 * it has no end), at most {@link KPI_SPARK_DAYS} (the last ones). A range with no start gets the maximum.
 */
export function seriesDays(query: HealthQuery): string[] {
  const last = dayStart(
    query.to === undefined ? new Date() : new Date(Date.parse(query.to) - 1),
  );
  const first =
    query.from === undefined
      ? last
      : dayStart(new Date(Date.parse(query.from)));
  const length =
    query.from === undefined
      ? KPI_SPARK_DAYS
      : Math.min(KPI_SPARK_DAYS, Math.max(1, (last - first) / DAY_MS + 1));
  return Array.from({ length }, (_, i) =>
    new Date(last - (length - 1 - i) * DAY_MS).toISOString().slice(0, 10),
  );
}

const count = z.coerce.number();
const dayRows = z.array(z.object({ day: z.string(), n: count }));

/** A count that the range may not hold, from a row set that has none for the day. */
function perDay<T extends { day: string }, U>(
  days: readonly string[],
  rows: readonly T[],
  make: (day: string, row: T | undefined) => U,
): U[] {
  const byDay = new Map(rows.map((r) => [r.day, r]));
  return days.map((day) => make(day, byDay.get(day)));
}

/**
 * Spans received per UTC day of reception, and the traces seen in the range by the day of their first
 * span in it (a trace counts once, so the days add up to the total). Two statements: the spans are a
 * count, the traces a group by trace id (sorted as `C`, hex ids need no collation).
 */
async function ingestReceived(
  tx: TenantTx,
  chain: LedgerContext,
  query: HealthQuery,
  days: readonly string[],
): Promise<Figure<IngestReceived>> {
  const [spans, traces, ever] = await Promise.all([
    tx.execute(sql`
      select to_char(d.day, 'YYYY-MM-DD') as day, d.n from (
        select date_trunc('day', e.received_at at time zone 'UTC') as day, count(*)::int as n
        from evidence_event e
        where ${chainSql("e", chain)} and e.kind = 'span' and e.redacted_at is null
          and ${inRange("e.received_at", query)}
        group by 1) d`),
    tx.execute(sql`
      select to_char(date_trunc('day', t.first_at at time zone 'UTC'), 'YYYY-MM-DD') as day, count(*)::int as n
      from (select min(e.received_at) as first_at
            from evidence_event e
            where ${chainSql("e", chain)} and e.kind = 'span' and e.trace_id is not null
              and ${inRange("e.received_at", query)}
            group by e.trace_id collate "C") t
      group by 1`),
    tx.execute(sql`
      select exists (select 1 from evidence_event e where ${chainSql("e", chain)} and e.kind = 'span') as found`),
  ]);
  if (z.array(z.object({ found: z.boolean() })).parse(ever)[0]?.found !== true)
    return unavailable("No span was received in this environment", null);
  const spanDays = dayRows.parse(spans);
  const traceDays = dayRows.parse(traces);
  const traceByDay = new Map(traceDays.map((r) => [r.day, r.n]));
  return available({
    spans: spanDays.reduce((n, r) => n + r.n, 0),
    traces: traceDays.reduce((n, r) => n + r.n, 0),
    byDay: perDay(days, spanDays, (day, r) => ({
      day,
      spans: r?.n ?? 0,
      traces: traceByDay.get(day) ?? 0,
    })),
  });
}

/** The last rejection of each key that has one, newest first. Only the last one is stored. */
async function keyRejections(
  tx: TenantTx,
  chain: LedgerContext,
  canReadKeys: boolean,
): Promise<Figure<KeyLastRejection[]>> {
  if (!canReadKeys) return unavailable("Your role cannot read API keys", null);
  const rows = await tx
    .select({
      id: apiKey.id,
      name: apiKey.name,
      at: apiKey.lastRejectedAt,
      reason: apiKey.lastRejectionReason,
    })
    .from(apiKey)
    .where(
      and(
        eq(apiKey.tenantId, chain.tenantId),
        eq(apiKey.projectId, chain.projectId),
        eq(apiKey.environmentId, chain.environmentId),
        isNotNull(apiKey.lastRejectedAt),
      ),
    )
    .orderBy(desc(apiKey.lastRejectedAt));
  return available(
    rows.flatMap((r): KeyLastRejection[] => {
      const reason = API_KEY_REJECTION_REASONS.find((x) => x === r.reason);
      return r.at === null || reason === undefined
        ? []
        : [
            {
              keyId: r.id,
              keyName: r.name,
              at: r.at.toISOString(),
              reason,
            },
          ];
    }),
  );
}

const runsRow = z.object({
  by_day: z.array(z.object({ day: z.string(), runs: count, failed: count })),
  total: count,
  failed: count,
  closed: count,
  p50_ms: z.coerce.number().nullable(),
  p95_ms: z.coerce.number().nullable(),
  not_through: count,
  last_total: count,
  last: z.array(
    z.object({
      name: z.string().nullable(),
      run_ref: z.string(),
      started_at: z.string(),
      status: z.enum(["ok", "failed", "open"]),
    }),
  ),
});

/** The pipeline figures of the range, from one pass over `pipeline_run_list` and `step_omission`. */
async function pipelineFigures(
  tx: TenantTx,
  chain: LedgerContext,
  query: HealthQuery,
  days: readonly string[],
): Promise<HealthData["pipelines"]> {
  if (!(await isInstrumented(tx, chain))) {
    const none = <T>(): Figure<T> =>
      unavailable(
        "No pipeline step was received in this environment",
        "Pipeline steps: ctxflow.step.name on the ingestion spans (the ctxflow SDK sends them)",
        DOCS.ingestion,
      );
    return {
      runs: none(),
      failedRuns: none(),
      notThrough: none(),
      duration: none(),
      lastRuns: none(),
    };
  }
  await withoutJit(tx);
  const rows = await tx.execute(sql`
    with r as materialized (
      select * from pipeline_run_list r where ${chainSql("r", chain)}),
    w as materialized (select * from r where ${inRange("r.started_at", query)}),
    nt as (
      select o.input_artifact_id::text || ':' || coalesce(o.input_version_id::text, '') as k
      from step_omission o
      where ${chainSql("o", chain)}
        and o.pipeline_id in (select pipeline_id from w where failed_steps > 0 and pipeline_id is not null)
      union
      select o.input_artifact_id::text || ':' || coalesce(o.input_version_id::text, '')
      from step_omission o
      where ${chainSql("o", chain)} and o.pipeline_id is null
        and o.trace_ref in (select trace_ref from w where failed_steps > 0 and pipeline_id is null)),
    l as materialized (
      select distinct on (coalesce(r.name, '')) r.name, r.run_ref, r.started_at,
             case when r.status = 'failed' then 'failed' when r.open then 'open' else 'ok' end as status
      from r order by coalesce(r.name, ''), r.started_at desc, r.run_ref desc)
    select
      (select coalesce(json_agg(json_build_object('day', d.day, 'runs', d.runs, 'failed', d.failed) order by d.day), '[]'::json)
       from (select ${dayOf("w.started_at")} as day, count(*)::int as runs,
                    (count(*) filter (where w.status = 'failed'))::int as failed
             from w group by 1) d) as by_day,
      (select count(*)::int from w) as total,
      (select (count(*) filter (where status = 'failed'))::int from w) as failed,
      (select (count(*) filter (where not open and ended_at is not null))::int from w) as closed,
      (select percentile_cont(0.5) within group (order by extract(epoch from ended_at - started_at) * 1000)
         from w where not open and ended_at is not null) as p50_ms,
      (select percentile_cont(0.95) within group (order by extract(epoch from ended_at - started_at) * 1000)
         from w where not open and ended_at is not null) as p95_ms,
      (select count(*)::int from nt) as not_through,
      (select count(*)::int from l) as last_total,
      (select coalesce(json_agg(json_build_object('name', x.name, 'run_ref', x.run_ref,
                'started_at', ${ISO("x.started_at")}, 'status', x.status) order by x.started_at desc, x.run_ref desc), '[]'::json)
       from (select * from l order by started_at desc, run_ref desc limit ${MAX_LAST_RUNS}) x) as last`);
  const row = runsRow.parse(rows[0]);
  const none = <T>(reason: string): Figure<T> => unavailable(reason, null);
  const runs: Figure<PipelineRunCounts> = available({
    total: row.total,
    byDay: perDay(days, row.by_day, (day, r) => ({ day, runs: r?.runs ?? 0 })),
  });
  const stepNames = await stepNamesOf(
    tx,
    chain,
    row.last.map((r) => r.run_ref),
  );
  const lastRuns: PipelineLastRun[] = row.last.map((r) => ({
    name: r.name,
    runRef: r.run_ref,
    stepNames: stepNames.get(r.run_ref)?.names ?? [],
    stepNameCount: stepNames.get(r.run_ref)?.count ?? 0,
    startedAt: r.started_at,
    status: r.status,
  }));
  const duration: Figure<RunDuration> =
    row.closed > 0 && row.p50_ms !== null && row.p95_ms !== null
      ? available({ p50Ms: row.p50_ms, p95Ms: row.p95_ms, runs: row.closed })
      : none("No finished run started in this range");
  return {
    runs,
    failedRuns:
      row.total > 0
        ? available(ratioOf(row.failed, row.total))
        : none("No run started in this range"),
    notThrough:
      row.total > 0
        ? available(row.not_through)
        : none("No run started in this range"),
    duration,
    lastRuns: available({
      runs: lastRuns,
      more: Math.max(0, row.last_total - lastRuns.length),
    }),
  };
}

const kindRows = z.array(z.object({ kind: z.string(), n: count }));

/** Artifacts and versions first seen in the range (`created_at` of the derived rows), per kind and per day. */
async function artifactsCreated(
  tx: TenantTx,
  chain: LedgerContext,
  query: HealthQuery,
  days: readonly string[],
): Promise<Figure<ArtifactsCreated>> {
  const [any, aKinds, vKinds, aDays, vDays] = await Promise.all([
    tx.execute(sql`
      select exists (select 1 from artifact a where ${chainSql("a", chain)}) as found`),
    tx.execute(sql`
      select a.kind, count(*)::int as n from artifact a
      where ${chainSql("a", chain)} and ${inRange("a.created_at", query)} group by 1`),
    tx.execute(sql`
      select a.kind, count(*)::int as n
      from artifact_version v
      join artifact a on a.tenant_id = v.tenant_id and a.project_id = v.project_id
                     and a.environment_id = v.environment_id and a.id = v.artifact_id
      where ${chainSql("v", chain)} and ${inRange("v.created_at", query)} group by 1`),
    tx.execute(sql`
      select ${dayOf("a.created_at")} as day, count(*)::int as n from artifact a
      where ${chainSql("a", chain)} and ${inRange("a.created_at", query)} group by 1`),
    tx.execute(sql`
      select ${dayOf("v.created_at")} as day, count(*)::int as n from artifact_version v
      where ${chainSql("v", chain)} and ${inRange("v.created_at", query)} group by 1`),
  ]);
  if (z.array(z.object({ found: z.boolean() })).parse(any)[0]?.found !== true)
    return unavailable(
      "No artifact was declared in this environment",
      "Pipeline steps or data.write spans that declare documents, chunks or records",
      DOCS.ingestion,
    );
  const artifacts = new Map(kindRows.parse(aKinds).map((r) => [r.kind, r.n]));
  const versions = new Map(kindRows.parse(vKinds).map((r) => [r.kind, r.n]));
  const kinds = [...new Set([...artifacts.keys(), ...versions.keys()])].sort();
  const aByDay = dayRows.parse(aDays);
  const vByDay = dayRows.parse(vDays);
  const vDay = new Map(vByDay.map((r) => [r.day, r.n]));
  return available({
    byKind: kinds.map((kind) => ({
      kind,
      artifacts: artifacts.get(kind) ?? 0,
      versions: versions.get(kind) ?? 0,
    })),
    byDay: perDay(
      days,
      aByDay.map((r) => ({ day: r.day, n: r.n })),
      (day, r) => ({ day, artifacts: r?.n ?? 0, versions: vDay.get(day) ?? 0 }),
    ),
  });
}

/** Documents that got a version after their first one in the range. */
async function documentsUpdated(
  tx: TenantTx,
  chain: LedgerContext,
  query: HealthQuery,
): Promise<Figure<number>> {
  const [any, rows] = await Promise.all([
    tx.execute(sql`
      select exists (select 1 from artifact a where ${chainSql("a", chain)} and a.kind = 'document') as found`),
    tx.execute(sql`
      select count(distinct v.artifact_id)::int as n
      from artifact_version v
      join artifact a on a.tenant_id = v.tenant_id and a.project_id = v.project_id
                     and a.environment_id = v.environment_id and a.id = v.artifact_id
      where ${chainSql("v", chain)} and a.kind = 'document' and ${inRange("v.created_at", query)}
        and exists (select 1 from artifact_version p
                    where p.tenant_id = v.tenant_id and p.project_id = v.project_id
                      and p.environment_id = v.environment_id
                      and p.artifact_id = v.artifact_id and p.id < v.id)`),
  ]);
  if (z.array(z.object({ found: z.boolean() })).parse(any)[0]?.found !== true)
    return unavailable(
      "No document was declared in this environment",
      "Pipeline steps that declare documents (kind document)",
      DOCS.ingestion,
    );
  return available(z.array(z.object({ n: count })).parse(rows)[0]?.n ?? 0);
}

const chunkRow = z.object({ written: count, deleted: count });

/** Chunk writes and deletes of the index events in the range; a baseline (`resync`) is no change. */
async function chunkWrites(
  tx: TenantTx,
  chain: LedgerContext,
  query: HealthQuery,
): Promise<Figure<ChunkWrites>> {
  const [any, rows] = await Promise.all([
    tx.execute(sql`
      select exists (select 1 from index_event i where ${chainSql("i", chain)}) as found`),
    tx.execute(sql`
      select (count(*) filter (where i.op in ('insert', 'update')))::int as written,
             (count(*) filter (where i.op = 'delete'))::int as deleted
      from index_event i
      where ${chainSql("i", chain)} and not i.resync and ${inRange("i.observed_at", query)}`),
  ]);
  if (z.array(z.object({ found: z.boolean() })).parse(any)[0]?.found !== true)
    return unavailable(
      "No index write was seen in this environment",
      `S9 ${SIGNAL_CATALOG.S9.name}: ${SIGNAL_CATALOG.S9.unlockedBy}`,
      signalGuidePath("S9"),
    );
  const row = chunkRow.parse(rows[0]);
  return available({ written: row.written, deleted: row.deleted });
}

/** What the data figures of Health read besides the database: the caller's access to API keys. */
export interface HealthDataAccess {
  canReadKeys: boolean;
}

/** The data figures that need no C6 (ingestion, pipelines, artifacts and chunks), in one batch. */
export async function healthData(
  tx: TenantTx,
  chain: LedgerContext,
  query: HealthQuery,
  access: HealthDataAccess,
): Promise<
  Omit<HealthData, "freshness" | "ingest"> & {
    ingest: Omit<HealthData["ingest"], "lastReceived">;
  }
> {
  const days = seriesDays(query);
  const [received, rejections, pipelines, created, documents, chunks] =
    await Promise.all([
      ingestReceived(tx, chain, query, days),
      keyRejections(tx, chain, access.canReadKeys),
      pipelineFigures(tx, chain, query, days),
      artifactsCreated(tx, chain, query, days),
      documentsUpdated(tx, chain, query),
      chunkWrites(tx, chain, query),
    ]);
  return {
    ingest: { received, rejections },
    pipelines,
    artifacts: { created, documentsUpdated: documents, chunks },
  };
}
