/**
 * The data side of Health (annex B of 7-3): what the ledger received, the pipeline runs, the
 * artifacts and the chunk writes, over `from` (inclusive) and `to` (exclusive). Every figure reads
 * `span` and its child tables, except the API keys (`api_key`); the pipeline runs come from the run
 * readers of the pipelines page; a figure whose signal is missing is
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
  partial,
  ratioOf,
  unavailable,
  type Figure,
  type Ratio,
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
import type {
  PipelineGroupPage,
  PipelineRunSummary,
  PipelinesQuery,
} from "#shared/pipelines";
import { MAX_STEP_NOT_THROUGH } from "#shared/pipelines";
import { API_KEY_REJECTION_REASONS } from "#shared/tenancy";
import { apiKey } from "../db/schema";
import type { LedgerContext } from "../ledger";
import type { TenantTx } from "../utils/tenant";
import { chainFilter } from "../trace/sql";
import { chunkEvents } from "./index-events";
import { isInstrumented, readRun, readRuns } from "./pipelines";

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
  const win = (column: string) => inRange(column, query);
  const [spans, traces, ever] = await Promise.all([
    tx.execute(sql`
      select to_char(d.day, 'YYYY-MM-DD') as day, d.n from (
        select date_trunc('day', e.received_at at time zone 'UTC') as day, count(*)::int as n
        from span e
        where ${chainFilter("e", chain)} and ${win("e.received_at")}
        group by 1) d`),
    tx.execute(sql`
      select to_char(date_trunc('day', t.first_at at time zone 'UTC'), 'YYYY-MM-DD') as day, count(*)::int as n
      from (select min(e.received_at) as first_at
            from span e
            where ${chainFilter("e", chain)} and ${win("e.received_at")}
            group by e.trace_id collate "C") t
      group by 1`),
    tx.execute(sql`
      select exists (select 1 from span e where ${chainFilter("e", chain)}
                     order by e.received_at limit 1) as found`),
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

/** Newest runs of the range the duration and the inputs not through are read from (the page size is the run list's). */
const RUN_SAMPLE = 500;
const RUN_PAGE = 50;
/** Runs with inputs not through whose detail is read to take the union of their inputs. */
const RUN_DETAIL_CAP = 50;

/** `percentile` (0..1) of `sorted`, linear between the two nearest values (as `percentile_cont`). */
function percentile(sorted: readonly number[], p: number): number {
  const at = (sorted.length - 1) * p;
  const low = Math.floor(at);
  const high = Math.ceil(at);
  return (
    (sorted[low] ?? 0) + ((sorted[high] ?? 0) - (sorted[low] ?? 0)) * (at - low)
  );
}

const runDayRows = z.array(z.object({ day: z.string(), runs: count }));

/**
 * Runs per UTC start day: the runs (distinct `pipeline_ref`) with a span received in the range
 * whose first start (`min(started_at)` of the run) is in the range too. The range narrows the
 * spans first (index `span_pipeline_received_idx`); each run's first start is one probe of
 * `span_pipeline_idx`.
 */
async function runCountsByDay(
  tx: TenantTx,
  chain: LedgerContext,
  query: HealthQuery,
): Promise<Map<string, number>> {
  const rows = await tx.execute(sql`
    select to_char(m.s at time zone 'UTC', 'YYYY-MM-DD') as day, count(*)::int as runs
    from (
      select distinct pipeline_ref from span
      where ${chainFilter("span", chain)} and pipeline_ref is not null
        and ${inRange("received_at", query)}
    ) c
    cross join lateral (
      select min(started_at) as s from span
      where ${chainFilter("span", chain)} and pipeline_ref = c.pipeline_ref
    ) m
    where ${inRange("m.s", query)}
    group by 1`);
  return new Map(runDayRows.parse(rows).map((r) => [r.day, r.runs]));
}

type RunRange = { from: string | undefined; to: string | undefined };

/** An unavailable figure with a reason and no docs link. */
function noneFigure<T>(reason: string): Figure<T> {
  return unavailable(reason, null);
}

/** The newest runs of the range (optionally of one status), paged up to the sample cap. */
async function pagedRuns(
  tx: TenantTx,
  chain: LedgerContext,
  range: RunRange,
  extra: Partial<PipelinesQuery>,
): Promise<{ items: PipelineRunSummary[]; cut: boolean }> {
  const items: PipelineRunSummary[] = [];
  let cursor: string | undefined;
  while (true) {
    const page = await readRuns(tx, chain, {
      ...range,
      ...extra,
      limit: RUN_PAGE,
      cursor,
    });
    if (!("items" in page)) throw new Error("expected a page of runs");
    items.push(...page.items);
    if (page.nextCursor === null) return { items, cut: false };
    if (items.length >= RUN_SAMPLE) return { items, cut: true };
    cursor = page.nextCursor;
  }
}

/** The duration figure of the closed runs of `sample`, partial when it is a sample of the range. */
function durationFigure(
  sample: readonly PipelineRunSummary[],
  sampleNote: string,
  sampled: boolean,
): Figure<RunDuration> {
  const closed = sample
    .filter((r) => !r.open && r.endedAt !== null)
    .map((r) => Date.parse(r.endedAt ?? "") - Date.parse(r.startedAt))
    .sort((x, y) => x - y);
  const measured: RunDuration = {
    p50Ms: percentile(closed, 0.5),
    p95Ms: percentile(closed, 0.95),
    runs: closed.length,
  };
  if (closed.length === 0)
    return noneFigure("No finished run started in this range");
  return sampled ? partial(measured, sampleNote) : available(measured);
}

/** The distinct inputs not through across `sample`: the union of the keys the run details list. */
async function notThroughInputs(
  tx: TenantTx,
  chain: LedgerContext,
  sample: readonly PipelineRunSummary[],
): Promise<{ inputs: number; listCut: boolean }> {
  const withInputs = sample.filter((r) => r.notThrough > 0);
  const inputKeys = new Set<string>();
  let listCut = withInputs.length > RUN_DETAIL_CAP;
  for (const r of withInputs.slice(0, RUN_DETAIL_CAP)) {
    const detail = await readRun(tx, chain, r.ref);
    for (const step of detail?.steps ?? []) {
      if (step.notThroughCount > step.notThrough.length) listCut = true;
      for (const i of step.notThrough) {
        inputKeys.add(`${i.kind}\u0000${i.ref}\u0000${i.versionKey}`);
      }
    }
  }
  return { inputs: inputKeys.size, listCut };
}

/** The last run of each of the first pipeline groups, newest group first. */
async function lastRunsOf(
  tx: TenantTx,
  chain: LedgerContext,
  groups: PipelineGroupPage["groups"],
): Promise<PipelineLastRun[]> {
  const lastRuns: PipelineLastRun[] = [];
  for (const g of groups.slice(0, MAX_LAST_RUNS)) {
    const page = await readRuns(tx, chain, {
      limit: 1,
      groupBy: "name",
      group: g.key,
    });
    const run = "items" in page ? page.items[0] : undefined;
    if (run === undefined) continue;
    let status: PipelineLastRun["status"] = "ok";
    if (run.status === "failed") status = "failed";
    else if (run.open) status = "open";
    lastRuns.push({
      name: run.name,
      runRef: run.ref,
      stepNames: run.stepNames,
      stepNameCount: run.stepNameCount,
      startedAt: run.startedAt,
      status,
    });
  }
  return lastRuns;
}

/** The failed-runs ratio figure; partial when the failed list was cut at the sample cap. */
function failedRunsFigure(
  failed: number,
  total: number,
  cut: boolean,
): Figure<Ratio> {
  if (total === 0) return noneFigure("No run started in this range");
  if (!cut) return available(ratioOf(failed, total));
  return partial(
    ratioOf(failed, total),
    `Counted from the newest ${RUN_SAMPLE} failed runs of the range.`,
  );
}

/** The not-through figure; partial when only a sample, or only the listed inputs, were read. */
function notThroughFigure(
  total: number,
  inputs: number,
  sampled: boolean,
  listCut: boolean,
  sampleNote: string,
): Figure<number> {
  if (total === 0) return noneFigure("No run started in this range");
  if (!sampled && !listCut) return available(inputs);
  const listNote = `Read from the runs with inputs not through, at most ${RUN_DETAIL_CAP} of them and ${MAX_STEP_NOT_THROUGH} inputs per step.`;
  return partial(inputs, sampled ? sampleNote : listNote);
}

/** The pipeline figures of the range, from the run readers of the pipelines page (`span`). */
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
  const range = { from: query.from, to: query.to };
  // The runs of the range are those that started in [from, to), exactly.
  const fromMs = query.from === undefined ? null : Date.parse(query.from);
  const toMs = query.to === undefined ? null : Date.parse(query.to);
  const startsInRange = (iso: string): boolean => {
    const t = Date.parse(iso);
    return (fromMs === null || t >= fromMs) && (toMs === null || t < toMs);
  };
  const perDay = await runCountsByDay(tx, chain, query);
  const total = [...perDay.values()].reduce((n, c) => n + c, 0);
  const sample = (await pagedRuns(tx, chain, range, {})).items.filter((r) =>
    startsInRange(r.startedAt),
  );
  const failedList = await pagedRuns(tx, chain, range, { status: "failed" });
  const failed = failedList.items.filter((r) =>
    startsInRange(r.startedAt),
  ).length;
  const runs: Figure<PipelineRunCounts> = available({
    total,
    byDay: days.map((day) => ({
      day,
      runs: perDay.get(day) ?? 0,
    })),
  });
  const sampled = sample.length < total;
  const sampleNote = `Read from ${sample.length} of the ${total} runs of the range (the newest).`;
  const { inputs, listCut } = await notThroughInputs(tx, chain, sample);
  const page = await readRuns(tx, chain, {
    from: undefined,
    to: undefined,
    limit: 1,
    groupBy: "name",
  });
  if (!("groups" in page)) throw new Error("expected the grouped runs");
  const lastRuns = await lastRunsOf(tx, chain, page.groups);
  return {
    runs,
    failedRuns: failedRunsFigure(failed, total, failedList.cut),
    notThrough: notThroughFigure(total, inputs, sampled, listCut, sampleNote),
    duration: durationFigure(sample, sampleNote, sampled),
    lastRuns: available({
      runs: lastRuns,
      more: Math.max(0, page.groups.length - lastRuns.length),
    }),
  };
}

/**
 * The artifacts (and versions of them) a span named for the first time in the range, as rows
 * `(kind, ref, version, first_at)`: the first time is the first span (by `received_at`) of the
 * environment that names it, so an artifact first seen before the range is not new. The range
 * narrows the spans first (the candidates); the first sighting of each is then one probe of
 * `span_artifact_ref_artifact_idx`.
 */
function newArtifacts(
  chain: LedgerContext,
  query: HealthQuery,
  withVersion: boolean,
): SQL {
  const version = (alias: string) =>
    sql.raw(
      `coalesce(nullif(${alias}.version_hash, ''), nullif(${alias}.version_label, ''))`,
    );
  const sameVersion = withVersion
    ? sql`and ${version("r2")} is not distinct from c.version`
    : sql``;
  return sql`
    select c.kind, c.ref, c.version, f.first_at
    from (
      select distinct r.artifact_kind as kind, r.artifact_ref as ref,
             ${withVersion ? version("r") : sql`null::text`} as version
      from span_artifact_ref r join span s on s.id = r.span_id
      where ${chainFilter("r", chain)} and r.artifact_kind <> '' and ${inRange("s.received_at", query)}
        ${withVersion ? sql`and ${version("r")} is not null` : sql``}) c
    cross join lateral (
      select min(s2.received_at) as first_at
      from span_artifact_ref r2 join span s2 on s2.id = r2.span_id
      where ${chainFilter("r2", chain)} and r2.artifact_kind = c.kind and r2.artifact_ref = c.ref
        ${sameVersion}) f
    where ${inRange("f.first_at", query)}`;
}

const kindDayRows = z.array(
  z.object({
    kind: z.string(),
    day: z.string(),
    n: count,
    updated: z.array(z.string()).nullable(),
  }),
);

/**
 * Artifacts and versions first seen in the range, per kind and per day, and the documents that got
 * a version after their first one. `newArtifacts` is evaluated twice (artifacts, versions): the
 * versions pass also lists the documents updated.
 */
async function artifactFigures(
  tx: TenantTx,
  chain: LedgerContext,
  query: HealthQuery,
  days: readonly string[],
): Promise<{
  created: Figure<ArtifactsCreated>;
  documentsUpdated: Figure<number>;
}> {
  const [any, artifactRows, versionRows] = await Promise.all([
    tx.execute(sql`
      select exists (select 1 from span_artifact_ref a
                     where ${chainFilter("a", chain)} and a.artifact_kind <> '') as found,
             exists (select 1 from span_artifact_ref a
                     where ${chainFilter("a", chain)} and a.artifact_kind = 'document') as documents`),
    tx.execute(sql`
      select n.kind, ${dayOf("n.first_at")} as day, count(*)::int as n, null::text[] as updated
      from (${newArtifacts(chain, query, false)}) n group by 1, 2`),
    tx.execute(sql`
      select n.kind, ${dayOf("n.first_at")} as day, count(*)::int as n,
             array_agg(distinct n.ref) filter (where n.kind = 'document' and exists (
               select 1 from span_artifact_ref p join span sp on sp.id = p.span_id
               where ${chainFilter("p", chain)} and p.artifact_kind = 'document' and p.artifact_ref = n.ref
                 and coalesce(nullif(p.version_hash, ''), nullif(p.version_label, '')) is not null
                 and coalesce(nullif(p.version_hash, ''), nullif(p.version_label, '')) <> n.version
                 and sp.received_at < n.first_at)) as updated
      from (${newArtifacts(chain, query, true)}) n group by 1, 2`),
  ]);
  const found = z
    .array(z.object({ found: z.boolean(), documents: z.boolean() }))
    .parse(any)[0];
  const noArtifacts = unavailable<ArtifactsCreated>(
    "No artifact was declared in this environment",
    "Pipeline steps or data.write spans that declare documents, chunks or records",
    DOCS.ingestion,
  );
  const noDocuments = unavailable<number>(
    "No document was declared in this environment",
    "Pipeline steps that declare documents (kind document)",
    DOCS.ingestion,
  );
  const artifacts = kindDayRows.parse(artifactRows);
  const versions = kindDayRows.parse(versionRows);
  const updated = new Set(versions.flatMap((r) => r.updated ?? []));
  const documentsUpdated =
    found?.documents === true ? available(updated.size) : noDocuments;
  if (found?.found !== true) return { created: noArtifacts, documentsUpdated };
  const sumBy = (
    rows: typeof artifacts,
    key: (r: (typeof artifacts)[number]) => string,
  ) => {
    const out = new Map<string, number>();
    for (const r of rows) out.set(key(r), (out.get(key(r)) ?? 0) + r.n);
    return out;
  };
  const aKind = sumBy(artifacts, (r) => r.kind);
  const vKind = sumBy(versions, (r) => r.kind);
  const aDay = sumBy(artifacts, (r) => r.day);
  const vDay = sumBy(versions, (r) => r.day);
  const kinds = [...new Set([...aKind.keys(), ...vKind.keys()])].sort();
  return {
    created: available({
      byKind: kinds.map((kind) => ({
        kind,
        artifacts: aKind.get(kind) ?? 0,
        versions: vKind.get(kind) ?? 0,
      })),
      byDay: perDay(
        days,
        [...aDay].map(([day, n]) => ({ day, n })),
        (day, r) => ({
          day,
          artifacts: r?.n ?? 0,
          versions: vDay.get(day) ?? 0,
        }),
      ),
    }),
    documentsUpdated,
  };
}

const chunkRow = z.object({ written: count, deleted: count });

/** Chunk writes and deletes of the index events received in the range; a baseline (`resync`) is no change. */
async function chunkWrites(
  tx: TenantTx,
  chain: LedgerContext,
  query: HealthQuery,
): Promise<Figure<ChunkWrites>> {
  const events = chunkEvents(chain, {
    keys: false,
    received: {
      from:
        query.from === undefined ? null : new Date(query.from).toISOString(),
      to: query.to === undefined ? null : new Date(query.to).toISOString(),
    },
  });
  const [row] = (
    await tx.execute(sql`
      select (count(*) filter (where i.op in ('insert', 'update') and not i.resync))::int as written,
             (count(*) filter (where i.op = 'delete' and not i.resync))::int as deleted,
             (count(*) > 0) as found
      from (${events}) i`)
  ).map((r) => chunkRow.extend({ found: z.boolean() }).parse(r));
  if (row === undefined || !row.found) {
    // No event in the range: tell "nothing in the range" from "nothing ever".
    const [ever] = await tx.execute<{ found: boolean }>(sql`
      select exists (select 1 from (${chunkEvents(chain, { keys: false })}) i) as found`);
    if (ever?.found === true) return available({ written: 0, deleted: 0 });
    return unavailable(
      "No index write was seen in this environment",
      `${SIGNAL_CATALOG.S9.name}: ${SIGNAL_CATALOG.S9.unlockedBy}`,
      signalGuidePath("S9"),
    );
  }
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
  const [received, rejections, pipelines, artifacts, chunks] =
    await Promise.all([
      ingestReceived(tx, chain, query, days),
      keyRejections(tx, chain, access.canReadKeys),
      pipelineFigures(tx, chain, query, days),
      artifactFigures(tx, chain, query, days),
      chunkWrites(tx, chain, query),
    ]);
  return {
    ingest: { received, rejections },
    pipelines,
    artifacts: { ...artifacts, chunks },
  };
}
