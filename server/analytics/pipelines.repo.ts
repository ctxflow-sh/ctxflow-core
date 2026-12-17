/**
 * Pipeline runs: the list, the detail of one run with its steps, and the step context of a turn.
 * A run is a `pipeline_ref` value: its carriers are the spans that hold it, a step is a carrier with
 * `step_name` (see `STEP_SQL`). Everything is read from `span` and its child tables, narrowing first
 * (the page of runs of a window, then the carriers of those runs) and computing after. Holds no
 * content. Every query pins the chain key.
 */
import { atOrAfterFloor } from "../db/ledger-floor";
import { notFound, validation } from "../errors";
import { sql, type SQL } from "drizzle-orm";
import { inList } from "./slice.repo";
import { z } from "zod";
import type { TurnStepContext } from "#shared/agent-read";
import type { OperationView } from "#shared/call-operations";
import {
  MAX_FACET_VALUES,
  MAX_PATH_ITEMS,
  MAX_RUN_CHILDREN,
  MAX_RUN_GROUPS,
  MAX_RUN_STEPS,
  MAX_STEP_CALLS,
  MAX_STEP_NOT_THROUGH,
  RUN_STEP_NAMES_SHOWN,
  type NotThroughInput,
  type PipelineFacets,
  type PipelineGroupBy,
  type PipelineGroupPage,
  type PipelineRunDetail,
  type PipelineRunError,
  type PipelineRunGraph,
  type RunItemPath,
  type RunItemPathQuery,
  type RunItemsPage,
  type RunItemsQuery,
  type PipelineRunGroup,
  type PipelineRunPage,
  type PipelineRunSummary,
  type PipelinesQuery,
  type StepView,
} from "#shared/pipelines";
import type { LedgerContext } from "../ledger";
import { spanLinkOf } from "../trace/refs";
import { chainFilter, spanChainFilter } from "../trace/trace.repo";
import {
  decodeJsonCursor,
  encodeJsonCursor,
  validCursorTime,
} from "../utils/page";
import { dbOf, type Tx } from "../utils/tenant";
import { turnRefOf } from "./refs.repo";
import {
  runErrorsOf,
  runOfSpans,
  runsWithErrorEvents,
  tracesOfRunsSql,
  withRun,
} from "./run-traces.repo";
import { readOperationViews } from "./turn-operations.repo";
import {
  candidatesOf,
  declaredOfStep,
  edgeFacts,
  lineageStepOf,
  loadStepArtifacts,
  stepEdges,
  notThroughOf,
  LATEST_ONLY,
  STEP_SQL,
  stepRow,
  stepRowsOf,
  supersededSteps,
  type LineageStep,
  type NotThrough,
  type StepArtifacts,
  type StepRow,
  type VersionRef,
} from "./step-lineage.repo";
import {
  buildRunModel,
  itemPath,
  itemsPage,
  runKinds,
  stepAncestorOf,
  type GraphStep,
  type Mention,
  type ParentSpan,
  type RunModel,
} from "./step-graph.rules";
import {
  labelTraces,
  MAX_TRACES_PER_LOAD,
  type LabeledTrace,
} from "./trace-labels.repo";
import { withoutJit } from "./lineage.repo";

/** A pipelines query whose window is optional: the health summary also reads runs of the whole environment. */
export type RunsQuery = Omit<PipelinesQuery, "from" | "to"> &
  Partial<Pick<PipelinesQuery, "from" | "to">>;

/** Most runs a grouped list reads (newest first); a longer window is cut and `groupsTruncated` says so. */
const MAX_GROUP_RUNS = 2000;
/** Runs one carrier read covers. */
const RUNS_PER_READ = 200;
/** Rounds of a list with a filter that needs the exact status of each run, before it hands back a short page. */
const MAX_LIST_ROUNDS = 8;
/** Most traces whose turns a run detail labels (the rest of its steps list no turns). */
const MAX_LABELED_TRACES = 500;

/** True when the environment has a pipeline run or a span that names an artifact (`ingest.*` included): a client with none is not instrumented. */
export async function isInstrumented(
  tx: Tx,
  chain: LedgerContext,
): Promise<boolean> {
  const rows = z
    .array(z.object({ found: z.boolean() }))
    .parse(
      await dbOf(tx).execute(
        sql`select (exists (select 1 from span where ${spanChainFilter("span", chain)} and pipeline_ref is not null) or exists (select 1 from span_artifact_ref r join span s on s.id = r.span_id where ${chainFilter("r", chain)} and ${atOrAfterFloor("s", chain)})) as found`,
      ),
    );
  return rows[0]?.found === true;
}

const smallest = (values: readonly (string | null)[]): string | null =>
  values.reduce<string | null>((a, b) => {
    if (b === null) return a;
    return a === null || b < a ? b : a;
  }, null);

/** What the carriers of one run say about it, before the lineage rules. */
interface RunFacts {
  ref: string;
  name: string | null;
  parentRef: string | null;
  startedText: string | null;
  startedIso: string | null;
  endedIso: string | null;
  open: boolean;
  traceCount: number;
  steps: StepRow[];
  /** Steps and lineage spans (`ingest.*`, `data.write`): what decides the status of the run. */
  units: StepRow[];
}

/** The run `ref` of each carrier row: the carriers grouped by `pipeline_ref`. */
function factsOf(rows: readonly StepRow[]): Map<string, RunFacts> {
  const by = new Map<string, StepRow[]>();
  for (const r of rows) {
    if (r.pipeline_ref === null) continue;
    by.set(r.pipeline_ref, [...(by.get(r.pipeline_ref) ?? []), r]);
  }
  const out = new Map<string, RunFacts>();
  for (const [ref, carriers] of by) {
    const steps = carriers
      .filter((c) => c.is_step)
      .sort(
        (a, b) =>
          (a.started_text ?? "").localeCompare(b.started_text ?? "", "en") ||
          a.span_id.localeCompare(b.span_id, "en"),
      );
    const timed = carriers.filter((c) => c.started_text !== null);
    const first = timed.reduce<StepRow | null>(
      (a, c) => (a === null || c.started_text! < a.started_text! ? c : a),
      null,
    );
    const ended = carriers.filter((c) => c.ended_text !== null);
    const last = ended.reduce<StepRow | null>(
      (a, c) => (a === null || c.ended_text! > a.ended_text! ? c : a),
      null,
    );
    const parent = smallest(carriers.map((c) => c.pipeline_parent_ref));
    out.set(ref, {
      ref,
      name: smallest(carriers.map((c) => c.pipeline_name)),
      parentRef: parent === ref ? null : parent,
      startedText: first?.started_text ?? null,
      startedIso: first?.started_iso ?? null,
      endedIso: last?.ended_iso ?? null,
      open: steps.some((s) => s.ended_text === null),
      traceCount: new Set(carriers.map((c) => c.trace_id)).size,
      steps,
      units: carriers.filter((c) => c.is_step || c.step_kind !== null),
    });
  }
  return out;
}

/**
 * The lineage spans (`ingest.*`, `data.write`) of the traces of the runs `refs` that carry no run
 * mark (a worker's spans), by the run each belongs to. They decide the status of the run like the
 * marked ones do. Narrow first (the traces of the runs, `span_pipeline_idx`), then label.
 */
async function unmarkedUnitsOf(
  tx: Tx,
  chain: LedgerContext,
  refs: readonly string[],
): Promise<Map<string, StepRow[]>> {
  const out = new Map<string, StepRow[]>();
  const rows = z.array(stepRow).parse(
    await dbOf(tx).execute(
      stepRowsOf(
        chain,
        sql`trace_id in (${tracesOfRunsSql(chain, refs)})
          and pipeline_ref is null and step_kind is not null and ${LATEST_ONLY}`,
      ),
    ),
  );
  if (rows.length === 0) return out;
  const ofRun = await runOfSpans(tx, chain, [
    ...new Set(rows.map((r) => r.trace_id)),
  ]);
  for (const r of withRun(rows, ofRun)) {
    // The run is the row's own, so that the retry rule (same run, same step) can take it over.
    if (r.pipeline_ref !== null) {
      out.set(r.pipeline_ref, [...(out.get(r.pipeline_ref) ?? []), r]);
    }
  }
  return out;
}

/** A run with the figures the lineage rules give it. */
interface RunRow extends RunFacts {
  parentName: string | null;
  status: "ok" | "failed";
  failedSteps: number;
  retriedSteps: number;
  /** Errors raised in the run outside a step: they fail the run and no later attempt takes them over. */
  runErrors: PipelineRunError[];
  notThrough: number;
  stepNames: string[];
  stepNameCount: number;
  workers: string[];
  lineage: LineageStep[];
  artifacts: ReadonlyMap<number, StepArtifacts>;
  superseded: ReadonlySet<number>;
  notThroughBy: ReadonlyMap<number, NotThrough[]>;
}

/**
 * The runs `refs` with their steps, status, failures and inputs not through: the carriers of those
 * runs (latest versions, by index `span_pipeline_idx`), then the artifacts of the failed steps and
 * of the steps that may have taken them over. `refs` is a page already narrowed.
 */
async function readRunRows(
  tx: Tx,
  chain: LedgerContext,
  refs: readonly string[],
): Promise<Map<string, RunRow>> {
  const out = new Map<string, RunRow>();
  if (refs.length === 0) return out;
  const facts = new Map<string, RunFacts>();
  for (let i = 0; i < refs.length; i += RUNS_PER_READ) {
    const chunk = refs.slice(i, i + RUNS_PER_READ);
    const rows = z
      .array(stepRow)
      .parse(
        await dbOf(tx).execute(
          stepRowsOf(
            chain,
            sql`pipeline_ref in ${inList(chunk)} and ${LATEST_ONLY}`,
          ),
        ),
      );
    const chunkFacts = factsOf(rows);
    for (const [ref, units] of await unmarkedUnitsOf(tx, chain, chunk)) {
      chunkFacts.get(ref)?.units.push(...units);
    }
    for (const [ref, f] of chunkFacts) facts.set(ref, f);
  }
  const allSteps = [...facts.values()].flatMap((f) =>
    f.steps.map(lineageStepOf),
  );
  const allUnits = [...facts.values()].flatMap((f) =>
    f.units.map(lineageStepOf),
  );
  const need = candidatesOf(allUnits);
  const artifacts =
    need.length === 0 ? new Map() : await loadStepArtifacts(tx, chain, need);
  const superseded = supersededSteps(allUnits, artifacts);
  const notThrough = notThroughOf(allSteps, artifacts, superseded);
  const runErrors = await runErrorsOf(tx, chain, [...facts.keys()]);
  const parentNames = await runNames(
    tx,
    chain,
    [...facts.values()].flatMap((f) =>
      f.parentRef === null ? [] : [f.parentRef],
    ),
  );
  for (const f of facts.values()) {
    const lineage = f.steps.map(lineageStepOf);
    const failed = f.units
      .map(lineageStepOf)
      .filter((s) => s.status === "failed" && !superseded.has(s.rowId));
    const names = [...new Set(f.steps.map((s) => s.step_name))];
    const errors = runErrors.get(f.ref) ?? [];
    out.set(f.ref, {
      ...f,
      parentName:
        f.parentRef === null ? null : (parentNames.get(f.parentRef) ?? null),
      status: failed.length > 0 || errors.length > 0 ? "failed" : "ok",
      // The figures count step executions, as the graph and the Executions tab do: the writer
      // units (`data.write`) of a step are inside `failed` for the run status only.
      failedSteps: lineage.filter(
        (s) => s.status === "failed" && !superseded.has(s.rowId),
      ).length,
      retriedSteps: lineage.filter(
        (s) => s.status === "failed" && superseded.has(s.rowId),
      ).length,
      runErrors: errors,
      notThrough: new Set(
        lineage.flatMap((s) =>
          (notThrough.get(s.rowId) ?? []).map(
            (n) => `${n.kind}\0${n.ref}\0${n.versionKey}`,
          ),
        ),
      ).size,
      stepNames: names.slice(0, RUN_STEP_NAMES_SHOWN),
      stepNameCount: names.length,
      workers: [...new Set(f.steps.map((s) => s.service_name ?? ""))],
      lineage,
      artifacts,
      superseded,
      notThroughBy: notThrough,
    });
  }
  return out;
}

/** The names of the runs `refs`: the smallest name any of their carriers gives. One probe of `span_pipeline_idx` per run. */
async function runNames(
  tx: Tx,
  chain: LedgerContext,
  refs: readonly string[],
): Promise<Map<string, string>> {
  const out = new Map<string, string>();
  if (refs.length === 0) return out;
  const rows = z
    .array(z.object({ pipeline_ref: z.string(), name: z.string() }))
    .parse(
      await dbOf(tx).execute(sql`
        select pipeline_ref, min(pipeline_name) as name from span
        where ${spanChainFilter("span", chain)} and pipeline_ref in ${inList([...new Set(refs)])}
          and pipeline_name is not null
        group by pipeline_ref`),
    );
  for (const r of rows) out.set(r.pipeline_ref, r.name);
  return out;
}

function summaryOf(r: RunRow): PipelineRunSummary {
  return {
    ref: r.ref,
    name: r.name,
    parentRef: r.parentRef,
    parentName: r.parentName,
    startedAt: r.startedIso ?? "",
    endedAt: r.endedIso,
    open: r.open,
    status: r.status,
    stepCount: r.steps.length,
    failedSteps: r.failedSteps,
    retriedSteps: r.retriedSteps,
    traceCount: r.traceCount,
    stepNames: r.stepNames,
    stepNameCount: r.stepNameCount,
    notThrough: r.notThrough,
  };
}

/** Keyset position of a page of runs: the order time (text, microseconds) and the ref of the last one. */
function decodeRunCursor(cursor: string): { startedAt: string; ref: string } {
  const [startedAt, ref] = decodeJsonCursor(cursor);
  if (
    typeof startedAt !== "string" ||
    typeof ref !== "string" ||
    ref === "" ||
    ref.length > 400 ||
    !validCursorTime(startedAt)
  ) {
    throw validation([], "Invalid cursor");
  }
  return { startedAt, ref };
}

/** The cursor text of a keyset position, `null` when there is no next page. */
function encodeRunCursor(
  at: { startedAt: string; ref: string } | null,
): string | null {
  if (at === null) return null;
  return Buffer.from(JSON.stringify([at.startedAt, at.ref])).toString(
    "base64url",
  );
}

/** `%` and `_` of user text are plain characters in a `like` pattern. */
const likeOf = (text: string): string => `%${text.replace(/[\\%_]/g, "\\$&")}%`;

/** The day `YYYY-MM-DD` of a group key, or a 400. */
function validDay(key: string): string {
  const day = /^\d{4}-\d{2}-\d{2}$/.test(key) ? Date.parse(key) : Number.NaN;
  if (Number.isNaN(day) || new Date(day).toISOString().slice(0, 10) !== key) {
    throw validation([], "Invalid group");
  }
  return key;
}

const AND = sql` and `;
const NOTHING = sql``;
const andOf = (conditions: SQL[]): SQL =>
  conditions.length === 0 ? NOTHING : sql`and ${sql.join(conditions, AND)}`;

/** What the page query cannot decide from the carriers alone and the rows must be checked for. */
interface ExactFilter {
  status?: "ok" | "failed";
  notThrough: boolean;
}

/** SQL count of the failed steps and lineage spans of a run, ignoring the retry and attempt rules (an upper bound of the failures: it counts a failed attempt that a later one took over, and old versions of a span). */
const RAW_FAILED = sql`count(*) filter (where (${STEP_SQL} or step_kind is not null) and status = 'error')`;

/** Adds the condition of one group (`groupBy` = `key`) to `having`, or to the exact filter for a status group. */
function groupCondition(
  groupBy: PipelineGroupBy,
  key: string,
  having: SQL[],
  exact: ExactFilter,
  zone: string,
): void {
  switch (groupBy) {
    case "name":
      having.push(sql`coalesce(min(pipeline_name), '') = ${key}`);
      break;
    case "worker":
      having.push(
        sql`bool_or(${STEP_SQL} and coalesce(service_name, '') = ${key})`,
      );
      break;
    case "day": {
      const day = validDay(key);
      // The bounds come from `Intl`, the same zone data that names the groups: the database never sees the zone.
      const from = firstInstantOfDay(day, zone);
      const to = firstInstantOfDay(nextDayOf(day), zone);
      having.push(
        sql`min(started_at) >= ${from}::timestamptz and min(started_at) < ${to}::timestamptz`,
      );
      break;
    }
    case "status":
      if (key === "ok") exact.status = "ok";
      else if (key === "failed") exact.status = "failed";
      else if (key === "notThrough") exact.notThrough = true;
      else {
        throw validation([], "Invalid group");
      }
      break;
  }
}

const offCarrierCache = new WeakMap<object, Map<string, string[]>>();

/**
 * The runs that fail without a failed carrier: a trace with a failed lineage span that carries no
 * run mark (a worker's span) in the window, or a run-level error event (`runsWithErrorEvents`). An
 * upper bound for the `failed` filter, since the exact status is read after. One
 * read per transaction and window, one statement and no cap: the failed spans of the window
 * (`span_status_idx`), then the runs marked in their traces, joined on the trace (the planner picks
 * a hash or a nested loop join by size). The window is not on the marked spans: the span that holds
 * the mark can arrive outside it.
 */
async function failedRunsOffCarrier(
  tx: Tx,
  chain: LedgerContext,
  query: RunsQuery,
): Promise<string[]> {
  const wantsFailed =
    query.status === "failed" ||
    (query.groupBy === "status" && query.group === "failed");
  if (!wantsFailed) return [];
  const key = `${query.from ?? ""}|${query.to ?? ""}`;
  const cache = offCarrierCache.get(tx) ?? new Map<string, string[]>();
  offCarrierCache.set(tx, cache);
  const known = cache.get(key);
  if (known !== undefined) return known;
  const marked = z
    .array(z.object({ pipeline_ref: z.string() }))
    .parse(
      await dbOf(tx).execute(sql`
        select distinct s.pipeline_ref
        from (
          select distinct f.trace_id from span f
          where ${spanChainFilter("f", chain)}
            and f.status = 'error' and f.step_kind is not null and f.pipeline_ref is null
            ${andOf(windowWhere(query))}
        ) t
        join span s on s.trace_id = t.trace_id
        where ${spanChainFilter("s", chain)} and s.pipeline_ref is not null`),
    )
    .map((r) => r.pipeline_ref);
  const refs = [
    ...new Set([
      ...marked,
      ...(await runsWithErrorEvents(tx, chain, {
        from: query.from,
        to: query.to,
      })),
    ]),
  ];
  cache.set(key, refs);
  return refs;
}

/**
 * The conditions of the query on the aggregates of one run (`having`), the conditions on its rows
 * (`where`) and what is left to check once the run is read (`exact`). Status is exact only after the
 * retry rule: SQL keeps the runs that may match for `failed` (an upper bound); `ok` has no SQL
 * bound, because a run with a failed attempt that a retry took over is `ok`.
 */
function runConditions(
  chain: LedgerContext,
  query: RunsQuery,
  offCarrier: readonly string[],
): { where: SQL[]; having: SQL[]; exact: ExactFilter } {
  const where: SQL[] = [];
  const having: SQL[] = [];
  const exact: ExactFilter = { notThrough: false };
  if (query.status !== undefined) exact.status = query.status;
  if (query.name !== undefined)
    having.push(sql`min(pipeline_name) = ${query.name}`);
  if (query.q !== undefined) {
    const like = likeOf(query.q);
    having.push(
      sql`(min(pipeline_name) ilike ${like} or pipeline_ref ilike ${like})`,
    );
  }
  if (query.worker !== undefined) {
    having.push(sql`bool_or(${STEP_SQL} and service_name = ${query.worker})`);
  }
  if (query.step !== undefined) {
    having.push(sql`bool_or(${STEP_SQL} and step_name = ${query.step})`);
  }
  if (query.artifactKind !== undefined && query.artifactRef !== undefined) {
    where.push(sql`pipeline_ref in (
      select s.pipeline_ref from span_artifact_ref r join span s on s.id = r.span_id
      where ${chainFilter("r", chain)} and ${atOrAfterFloor("s", chain)} and r.artifact_kind = ${query.artifactKind}
        and r.artifact_ref = ${query.artifactRef} and s.pipeline_ref is not null)`);
  }
  if (query.groupBy !== undefined && query.group !== undefined) {
    groupCondition(
      query.groupBy,
      query.group,
      having,
      exact,
      query.tz ?? "UTC",
    );
  }
  if (exact.status === "failed" || exact.notThrough) {
    // A failed lineage span of a worker carries no run mark, and a run-level error is an event of an unmarked span: the runs they name may be failed too.
    having.push(
      offCarrier.length === 0
        ? sql`${RAW_FAILED} > 0`
        : sql`(${RAW_FAILED} > 0 or pipeline_ref in (select u from unnest(${sql.param([...offCarrier])}::text[]) as u))`,
    );
  }
  return { where, having, exact };
}

/** The time window of the query, on `received_at` (the indexed column), as conditions on `span`. */
function windowWhere(query: RunsQuery): SQL[] {
  const found: SQL[] = [];
  if (query.from !== undefined) {
    found.push(sql`received_at >= ${query.from}::timestamptz`);
  }
  if (query.to !== undefined)
    found.push(sql`received_at < ${query.to}::timestamptz`);
  return found;
}

const pageRows = z.array(
  z.object({ pipeline_ref: z.string(), order_at: z.string() }),
);

/** The order key of a run in the page query: the first start of its carriers, `epoch` when none has one. */
const ORDER_AT = sql`coalesce(min(started_at), 'epoch'::timestamptz)`;

/**
 * Narrow: the runs of the window newest first, by the first start of their carriers (index
 * `span_pipeline_received_idx`), with the filters on their aggregates. Compute nothing else.
 */
async function pageOfRuns(
  tx: Tx,
  chain: LedgerContext,
  query: RunsQuery,
  conditions: { where: SQL[]; having: SQL[] },
  after: { startedAt: string; ref: string } | null,
  limit: number | null,
): Promise<{ ref: string; orderAt: string }[]> {
  const having = [...conditions.having];
  if (after !== null) {
    having.push(
      sql`(${ORDER_AT}, pipeline_ref) < (${after.startedAt}::timestamptz, ${after.ref})`,
    );
  }
  const havingSql =
    having.length === 0 ? NOTHING : sql`having ${sql.join(having, AND)}`;
  const limitSql = limit === null ? NOTHING : sql`limit ${limit}`;
  const rows = pageRows.parse(
    await dbOf(tx).execute(sql`
      select pipeline_ref, (${ORDER_AT})::text as order_at
      from span
      where ${spanChainFilter("span", chain)} and pipeline_ref is not null
        ${andOf([...windowWhere(query), ...conditions.where])}
      group by pipeline_ref
      ${havingSql}
      order by ${ORDER_AT} desc, pipeline_ref desc
      ${limitSql}`),
  );
  return rows.map((r) => ({ ref: r.pipeline_ref, orderAt: r.order_at }));
}

/** True when the run passes the filters that need its steps read. */
const passes = (r: RunRow, exact: ExactFilter): boolean =>
  (exact.status === undefined || r.status === exact.status) &&
  (!exact.notThrough || r.notThrough > 0);

/** The runs of a read that exist and pass the exact filters, with their order time. */
function passingRuns(
  refs: readonly { ref: string; orderAt: string }[],
  rows: ReadonlyMap<string, RunRow>,
  exact: ExactFilter,
): { row: RunRow; orderAt: string }[] {
  const found: { row: RunRow; orderAt: string }[] = [];
  for (const r of refs) {
    const row = rows.get(r.ref);
    if (row !== undefined && passes(row, exact)) {
      found.push({ row, orderAt: r.orderAt });
    }
  }
  return found;
}

/**
 * The runs of the environment, newest first (keyset on the order time and ref), whose carriers
 * arrived in `from` .. `to`, narrowed by the filters; with `groupBy` and `group`, the runs of that
 * group. A filter on the exact status of a run (the retry rule) reads runs in rounds until the page
 * is full.
 */
async function listRuns(
  tx: Tx,
  chain: LedgerContext,
  query: RunsQuery,
): Promise<PipelineRunPage> {
  let after = query.cursor === undefined ? null : decodeRunCursor(query.cursor);
  const conditions = runConditions(
    chain,
    query,
    await failedRunsOffCarrier(tx, chain, query),
  );
  const needsRows =
    conditions.exact.status !== undefined || conditions.exact.notThrough;
  const take = query.limit + 1;
  const found: { row: RunRow; orderAt: string }[] = [];
  let more = false;
  for (let round = 0; round < MAX_LIST_ROUNDS; round++) {
    const batch = needsRows ? Math.max(take * 2, 50) : take;
    const refs = await pageOfRuns(tx, chain, query, conditions, after, batch);
    const rows = await readRunRows(
      tx,
      chain,
      refs.map((r) => r.ref),
    );
    found.push(...passingRuns(refs, rows, conditions.exact));
    const last = refs.at(-1);
    if (last === undefined || refs.length < batch) {
      more = false;
      break;
    }
    after = { startedAt: last.orderAt, ref: last.ref };
    more = true;
    if (found.length >= take || !needsRows) break;
  }
  const page = found.slice(0, query.limit);
  const last = page.at(-1);
  // A full page continues after its last run. A short page that ran out of rounds continues after
  // the last run read (found or not), so no run is skipped.
  let cursorAt = more ? after : null;
  if (found.length > query.limit && last !== undefined) {
    cursorAt = { startedAt: last.orderAt, ref: last.row.ref };
  }
  const instrumented = await isInstrumented(tx, chain);
  return {
    items: page.map((p) => summaryOf(p.row)),
    nextCursor: encodeRunCursor(cursorAt),
    instrumented,
  };
}

const STATUS_LABELS: Record<string, string> = {
  failed: "Failed",
  notThrough: "Inputs not through",
  ok: "Ok",
};

const EMPTY_LABELS: Partial<Record<PipelineGroupBy, string>> = {
  name: "Unnamed",
  worker: "No service name",
};

/** Words of a group by its key. */
function groupLabel(groupBy: PipelineGroupBy, key: string): string {
  if (groupBy === "status") return STATUS_LABELS[key] ?? key;
  if (key !== "") return key;
  return EMPTY_LABELS[groupBy] ?? key;
}

const dayFormats = new Map<string, Intl.DateTimeFormat>();

/** The calendar day `YYYY-MM-DD` of an ISO instant in an IANA zone. */
function dayInZone(iso: string, zone: string): string {
  let f = dayFormats.get(zone);
  if (f === undefined) {
    f = new Intl.DateTimeFormat("en-CA", {
      timeZone: zone,
      year: "numeric",
      month: "2-digit",
      day: "2-digit",
    });
    dayFormats.set(zone, f);
  }
  return f.format(new Date(iso));
}

/** `YYYY-MM-DD` of the day after `day`. */
function nextDayOf(day: string): string {
  return new Date(Date.parse(day) + 86_400_000).toISOString().slice(0, 10);
}

/**
 * The first instant (ISO) of the calendar day `day` in `zone`: the smallest instant whose day in the
 * zone is `day` or later, found by bisection on `dayInZone`. A day with a DST change starts where the
 * zone says it does, and a midnight that does not exist gives the first instant after it.
 */
function firstInstantOfDay(day: string, zone: string): string {
  // The offset of any zone is within a day of UTC, so the start lies within 30 hours of UTC midnight.
  let low = Date.parse(day) - 30 * 3_600_000;
  let high = Date.parse(day) + 30 * 3_600_000;
  while (low < high) {
    const mid = Math.floor((low + high) / 2);
    if (dayInZone(new Date(mid).toISOString(), zone) >= day) high = mid;
    else low = mid + 1;
  }
  return new Date(low).toISOString();
}

/** The group keys a run falls in: every worker of its steps, `failed` or `ok` and also `notThrough`, one of the others. */
function keysOf(r: RunRow, groupBy: PipelineGroupBy, zone: string): string[] {
  switch (groupBy) {
    case "name":
      return [r.name ?? ""];
    case "day":
      return [r.startedIso === null ? "" : dayInZone(r.startedIso, zone)];
    case "worker":
      return r.workers;
    case "status":
      return r.notThrough > 0 ? [r.status, "notThrough"] : [r.status];
  }
}

/** The runs of a grouped read (newest first) and the groups they fall in, as `listRunGroups` builds them. */
async function groupedRuns(
  tx: Tx,
  chain: LedgerContext,
  query: RunsQuery,
  groupBy: PipelineGroupBy,
): Promise<{
  ordered: PipelineRunGroup[];
  refs: { ref: string; orderAt: string }[];
  rows: ReadonlyMap<string, RunRow>;
  truncated: boolean;
}> {
  const conditions = runConditions(
    chain,
    query,
    await failedRunsOffCarrier(tx, chain, query),
  );
  const refs = await pageOfRuns(
    tx,
    chain,
    query,
    conditions,
    null,
    MAX_GROUP_RUNS + 1,
  );
  const rows = await readRunRows(
    tx,
    chain,
    refs.slice(0, MAX_GROUP_RUNS).map((r) => r.ref),
  );
  const groups = new Map<string, PipelineRunGroup>();
  for (const r of rows.values()) {
    if (!passes(r, conditions.exact)) continue;
    for (const key of keysOf(r, groupBy, query.tz ?? "UTC")) {
      const known = groups.get(key) ?? {
        key,
        label: groupLabel(groupBy, key),
        runs: 0,
        failedRuns: 0,
        notThroughRuns: 0,
        lastStartedAt: "",
      };
      known.runs += 1;
      if (r.status === "failed") known.failedRuns += 1;
      if (r.notThrough > 0) known.notThroughRuns += 1;
      if ((r.startedIso ?? "") > known.lastStartedAt) {
        known.lastStartedAt = r.startedIso ?? "";
      }
      groups.set(key, known);
    }
  }
  const ordered = [...groups.values()].sort(
    (a, b) =>
      b.lastStartedAt.localeCompare(a.lastStartedAt, "en") ||
      a.key.localeCompare(b.key, "en"),
  );
  return { ordered, refs, rows, truncated: refs.length > MAX_GROUP_RUNS };
}

/**
 * The runs the filters select, grouped by `groupBy` (newest group first, at most `MAX_RUN_GROUPS`):
 * the runs, those with a failed step and those with inputs not through, and the start of the
 * newest. It reads at most `MAX_GROUP_RUNS` runs, newest first; a longer window sets
 * `groupsTruncated`.
 */
async function listRunGroups(
  tx: Tx,
  chain: LedgerContext,
  query: RunsQuery,
  groupBy: PipelineGroupBy,
): Promise<PipelineGroupPage> {
  const { ordered, truncated } = await groupedRuns(tx, chain, query, groupBy);
  return {
    groups: ordered.slice(0, MAX_RUN_GROUPS),
    groupsTruncated: ordered.length > MAX_RUN_GROUPS || truncated,
    instrumented: await isInstrumented(tx, chain),
  };
}

/**
 * The newest run of each of the first `count` pipelines (the groups by name of `readRuns`, newest
 * group first), and how many groups there are (at most `MAX_RUN_GROUPS`). The newest run of a name
 * is among the newest runs the groups were read from, so it is taken from them: no read per group.
 * A run is matched to its group by `RunRow.name` (the smallest name among its latest span versions),
 * not by `coalesce(min(pipeline_name), '')` over all versions as the per-group read did: the two
 * differ only when a carrier is renamed between versions.
 */
export async function readLastRuns(
  tx: Tx,
  chain: LedgerContext,
  count: number,
): Promise<{ runs: PipelineRunSummary[]; groups: number }> {
  await withoutJit(tx);
  const { ordered, refs, rows } = await groupedRuns(
    tx,
    chain,
    { limit: 1 },
    "name",
  );
  const runs = ordered.slice(0, count).flatMap((g) => {
    for (const { ref } of refs) {
      const row = rows.get(ref);
      if (row !== undefined && (row.name ?? "") === g.key)
        return [summaryOf(row)];
    }
    return [];
  });
  return { runs, groups: Math.min(ordered.length, MAX_RUN_GROUPS) };
}

/** The runs of a query: the groups when it groups with no group chosen, else a page of runs. */
export async function readRuns(
  tx: Tx,
  chain: LedgerContext,
  query: RunsQuery,
): Promise<PipelineRunPage | PipelineGroupPage> {
  await withoutJit(tx);
  return query.groupBy !== undefined && query.group === undefined
    ? listRunGroups(tx, chain, query, query.groupBy)
    : listRuns(tx, chain, query);
}

/** Distinct values of one text column, sorted, one past the cap. */
async function distinctTexts(tx: Tx, query: SQL): Promise<string[]> {
  return z
    .array(z.object({ value: z.string() }))
    .parse(await dbOf(tx).execute(query))
    .map((r) => r.value);
}

/** Pipeline names, workers, step names and artifact kinds of the environment: what the filter pickers offer. */
export async function pipelineFacets(
  tx: Tx,
  chain: LedgerContext,
): Promise<PipelineFacets> {
  const cap = sql`limit ${MAX_FACET_VALUES + 1}`;
  const carriers = sql`${spanChainFilter("span", chain)} and pipeline_ref is not null`;
  const [names, workers, steps, kinds] = await Promise.all([
    distinctTexts(
      tx,
      sql`select distinct pipeline_name as value from span
          where ${carriers} and pipeline_name is not null order by 1 ${cap}`,
    ),
    distinctTexts(
      tx,
      sql`select distinct service_name as value from span
          where ${carriers} and ${STEP_SQL} and service_name is not null order by 1 ${cap}`,
    ),
    distinctTexts(
      tx,
      sql`select distinct step_name as value from span
          where ${carriers} and ${STEP_SQL} order by 1 ${cap}`,
    ),
    distinctTexts(
      tx,
      sql`select distinct artifact_kind as value from span_artifact_ref r join span s on s.id = r.span_id
          where ${chainFilter("r", chain)} and ${atOrAfterFloor("s", chain)} and r.artifact_kind <> '' order by 1 ${cap}`,
    ),
  ]);
  const cut = (v: string[]): string[] => v.slice(0, MAX_FACET_VALUES);
  return {
    names: cut(names),
    workers: cut(workers),
    steps: cut(steps),
    artifactKinds: cut(kinds),
    truncated: [names, workers, steps, kinds].some(
      (v) => v.length > MAX_FACET_VALUES,
    ),
  };
}

/** The steps that contain `step` in time inside one trace: the innermost, or null at the top. */
function enclosingStep(
  step: StepRow,
  same: readonly StepRow[],
): StepRow | null {
  if (step.started_text === null || step.ended_text === null) return null;
  const containers = same.filter(
    (x) =>
      x.span_id !== step.span_id &&
      x.started_text !== null &&
      x.ended_text !== null &&
      x.started_text <= step.started_text! &&
      x.ended_text >= step.ended_text!,
  );
  return (
    containers.sort(
      (a, b) =>
        b.started_text!.localeCompare(a.started_text!, "en") ||
        a.ended_text!.localeCompare(b.ended_text!, "en") ||
        a.span_id.localeCompare(b.span_id, "en"),
    )[0] ?? null
  );
}

/** The labelled traces of the steps, at most `MAX_LABELED_TRACES`. */
async function labelStepTraces(
  tx: Tx,
  chain: LedgerContext,
  steps: readonly StepRow[],
): Promise<Map<string, LabeledTrace>> {
  const traceIds = [...new Set(steps.map((s) => s.trace_id))].slice(
    0,
    MAX_LABELED_TRACES,
  );
  const traces = new Map<string, LabeledTrace>();
  for (let i = 0; i < traceIds.length; i += MAX_TRACES_PER_LOAD) {
    const loaded = await labelTraces(
      tx,
      chain,
      traceIds.slice(i, i + MAX_TRACES_PER_LOAD),
    );
    for (const [id, t] of loaded) traces.set(id, t);
  }
  return traces;
}

/**
 * Most steps of a run detail whose calls are read. Each step is one read of the application spans
 * of its trace, so a run of thousands of steps would run thousands of reads. The steps after the
 * first `MAX_CALL_STEPS` list no calls and are not marked as truncated.
 */
const MAX_CALL_STEPS = 100;

/** HTTP, database and MCP calls of each step that belong to no turn, by `trace/span` of the step. */
async function stepCalls(
  tx: Tx,
  chain: LedgerContext,
  steps: readonly StepRow[],
  traces: ReadonlyMap<string, LabeledTrace>,
): Promise<Map<string, { calls: OperationView[]; truncated: boolean }>> {
  const out = new Map<string, { calls: OperationView[]; truncated: boolean }>();
  for (const s of steps.slice(0, MAX_CALL_STEPS)) {
    const trace = traces.get(s.trace_id);
    if (trace === undefined) continue;
    const { operations, truncated } = await readOperationViews(
      tx,
      chain,
      s.trace_id,
      { stepSpanId: s.span_id, trace },
      MAX_STEP_CALLS,
    );
    out.set(`${s.trace_id}/${s.span_id}`, { calls: operations, truncated });
  }
  return out;
}

/** Turns of the agents that ran inside each step, by `trace/span` of the step. */
function stepTurns(
  traces: ReadonlyMap<string, LabeledTrace>,
): Map<string, StepView["turns"]> {
  const out = new Map<string, StepView["turns"]>();
  for (const trace of traces.values()) {
    const turns = [...trace.labels.turns].sort(
      (a, b) =>
        (a.startedAt ?? "").localeCompare(b.startedAt ?? "", "en") ||
        a.turnSpanId.localeCompare(b.turnSpanId, "en"),
    );
    for (const t of turns) {
      if (t.step.value === null) continue;
      const key = `${trace.traceId}/${t.step.value}`;
      out.set(key, [
        ...(out.get(key) ?? []),
        {
          ref: turnRefOf({ traceId: trace.traceId, spanId: t.turnSpanId }),
          seq: null,
          agentName: t.agent,
        },
      ]);
    }
  }
  return out;
}

/**
 * The span id of the step each step runs in, by `trace/span` of the step. The parent comes from the
 * span parent chain (`stepAncestorOf`), skipping spans that are not steps; only when the chain finds
 * no step (a parent span never received, a trace left unlabelled) does time containment decide.
 * A step whose nearest step ancestor is not a step of this run has no parent. `rows` are the spans
 * to place (the steps, or the lineage spans under them) and `steps` the steps of the run.
 */
function stepParents(
  rows: readonly StepRow[],
  steps: readonly StepRow[],
  traces: ReadonlyMap<string, LabeledTrace>,
): Map<string, string | null> {
  const inRun = new Set(steps.map((s) => `${s.trace_id}/${s.span_id}`));
  const byTrace = new Map<string, StepRow[]>();
  for (const s of steps) {
    byTrace.set(s.trace_id, [...(byTrace.get(s.trace_id) ?? []), s]);
  }
  const spansOf = new Map<string, Map<string, ParentSpan>>();
  for (const t of traces.values()) {
    spansOf.set(
      t.traceId,
      new Map(
        t.spans.map((x) => [
          x.spanId,
          { parentSpanId: x.parentSpanId, isStep: x.stepName !== null },
        ]),
      ),
    );
  }
  const out = new Map<string, string | null>();
  for (const s of rows) {
    const chain = stepAncestorOf(
      s.span_id,
      spansOf.get(s.trace_id) ?? new Map(),
    );
    const parent =
      chain === null
        ? (enclosingStep(s, byTrace.get(s.trace_id) ?? [])?.span_id ?? null)
        : chain;
    out.set(
      `${s.trace_id}/${s.span_id}`,
      parent !== null && inRun.has(`${s.trace_id}/${parent}`) ? parent : null,
    );
  }
  return out;
}

/** The steps of a run (at most `MAX_RUN_STEPS`), their artifacts and the step each runs in: what the run detail and the step graph share. */
interface RunSteps {
  run: RunRow;
  steps: StepRow[];
  truncated: boolean;
  artifacts: Map<number, StepArtifacts>;
  traces: Map<string, LabeledTrace>;
  parents: Map<string, string | null>;
}

async function loadRunSteps(
  tx: Tx,
  chain: LedgerContext,
  run: RunRow,
): Promise<RunSteps> {
  const steps = run.steps.slice(0, MAX_RUN_STEPS);
  const artifacts = await loadStepArtifacts(
    tx,
    chain,
    steps.map((s) => s.id),
  );
  const traces = await labelStepTraces(tx, chain, steps);
  return {
    run,
    steps,
    truncated: run.steps.length > MAX_RUN_STEPS,
    artifacts,
    traces,
    parents: stepParents(steps, steps, traces),
  };
}

/** The run `runRef` with its children and steps; null when the environment has no such run. */
export async function readRun(
  tx: Tx,
  chain: LedgerContext,
  runRef: string,
): Promise<PipelineRunDetail | null> {
  await withoutJit(tx);
  const runs = await readRunRows(tx, chain, [runRef]);
  const run = runs.get(runRef);
  if (run === undefined) return null;
  const childRefs = z
    .array(z.object({ pipeline_ref: z.string() }))
    .parse(
      await dbOf(tx).execute(sql`
        select pipeline_ref from span
        where ${spanChainFilter("span", chain)} and pipeline_parent_ref = ${runRef}
          and pipeline_ref is not null and pipeline_ref <> ${runRef}
        group by pipeline_ref
        order by min(started_at) nulls last, pipeline_ref
        limit ${MAX_RUN_CHILDREN}`),
    )
    .map((r) => r.pipeline_ref);
  const children = await readRunRows(tx, chain, childRefs);
  const loaded = await loadRunSteps(tx, chain, run);
  const { steps, artifacts: own, traces, parents } = loaded;
  const turns = stepTurns(traces);
  const calls = await stepCalls(tx, chain, steps, traces);
  return {
    ...summaryOf(run),
    children: childRefs.flatMap((ref) => {
      const c = children.get(ref);
      return c === undefined ? [] : [summaryOf(c)];
    }),
    runErrors: run.runErrors,
    stepsTruncated: loaded.truncated,
    steps: steps.map((s): StepView => {
      const lineage = run.lineage.find((l) => l.rowId === s.id)!;
      const facts = edgeFacts(lineage, own.get(s.id));
      const notThrough = run.notThroughBy.get(s.id) ?? [];
      return {
        name: s.step_name,
        status: lineage.status,
        superseded: run.superseded.has(s.id),
        attempt: s.step_attempt,
        startedAt: s.started_iso ?? "",
        endedAt: s.ended_iso,
        serviceName: s.service_name,
        runRef,
        traceId: s.trace_id,
        spanId: s.span_id,
        span: spanLinkOf(chain.environmentId, s.trace_id, s.span_id),
        declared: declaredOfStep(s),
        parentSpanRef: parents.get(`${s.trace_id}/${s.span_id}`) ?? null,
        inputs: facts.inputs,
        outputs: facts.outputs,
        discarded: facts.discarded,
        turns: turns.get(`${s.trace_id}/${s.span_id}`) ?? [],
        calls: calls.get(`${s.trace_id}/${s.span_id}`)?.calls ?? [],
        callsTruncated:
          calls.get(`${s.trace_id}/${s.span_id}`)?.truncated ?? false,
        notThrough: notThrough
          .slice(0, MAX_STEP_NOT_THROUGH)
          .map((n): NotThroughInput => ({
            kind: n.kind,
            ref: n.ref,
            versionLabel: n.versionLabel,
            versionKey: n.versionKey,
          })),
        notThroughCount: notThrough.length,
      };
    }),
  };
}

/**
 * The step a turn runs in: its name and status, and the run page it belongs to (null when it has
 * none). `stepSpanId` is the span id of the step span of the turn (`TraceTurn.step.value`).
 */
export async function stepContextOf(
  tx: Tx,
  chain: LedgerContext,
  traceId: string,
  stepSpanId: string,
): Promise<TurnStepContext | null> {
  const rows = z
    .array(stepRow)
    .parse(
      await dbOf(tx).execute(
        stepRowsOf(
          chain,
          sql`trace_id = ${traceId} and span_id = ${stepSpanId}`,
        ),
      ),
    );
  const s = rows[0];
  if (s === undefined) return null;
  const trace = (await labelTraces(tx, chain, [traceId])).get(traceId);
  const runRef =
    trace?.labels.spans.get(stepSpanId)?.run.value ?? s.pipeline_ref;
  const runName =
    runRef === null
      ? null
      : ((await runNames(tx, chain, [runRef])).get(runRef) ?? null);
  return {
    runRef,
    runName,
    stepName: s.step_name,
    stepStatus: s.status === "error" ? "failed" : "ok",
    attempt: s.step_attempt,
  };
}

/** The model of the run `runRef` for the graph reads; null when the environment has no such run. */
async function loadRunModel(
  tx: Tx,
  chain: LedgerContext,
  runRef: string,
): Promise<{ model: RunModel; truncated: boolean } | null> {
  await withoutJit(tx);
  const run = (await readRunRows(tx, chain, [runRef])).get(runRef);
  if (run === undefined) return null;
  const { steps, artifacts, parents, traces, truncated } = await loadRunSteps(
    tx,
    chain,
    run,
  );
  // The record writes (`data.write`) are lineage spans, not steps: each belongs to the step it runs in.
  // By start, then span, so that a cut keeps the same writers on every read.
  const allWriters = run.units
    .filter((u) => !u.is_step && u.step_kind === "data-write")
    .sort(
      (a, b) =>
        (a.started_text ?? "").localeCompare(b.started_text ?? "", "en") ||
        a.span_id.localeCompare(b.span_id, "en"),
    );
  const writers = allWriters.slice(0, MAX_RUN_STEPS);
  const writerArtifacts = await loadStepArtifacts(
    tx,
    chain,
    writers.map((w) => w.id),
  );
  const writerParents = stepParents(writers, steps, traces);
  const nameOfStep = new Map(
    steps.map((s) => [`${s.trace_id}/${s.span_id}`, s.step_name]),
  );
  const mention = (v: VersionRef): Mention => ({
    kind: v.kind,
    ref: v.ref,
    versionKey: v.versionKey,
    versionLabel: v.versionLabel,
  });
  const graphStepOf = (
    s: StepRow,
    a: StepArtifacts | undefined,
    name: string,
    parentSpanId: string | null,
    writer: boolean,
  ): GraphStep => {
    const lineage = lineageStepOf(s);
    const edges = stepEdges(
      lineage,
      a ?? { inputs: [], outputs: [], documents: [], pairs: [] },
    );
    return {
      traceId: s.trace_id,
      spanId: s.span_id,
      name,
      parentSpanId,
      writer,
      failed: lineage.status === "failed",
      superseded: run.superseded.has(s.id),
      startedText: s.started_text,
      startedIso: s.started_iso,
      endedText: s.ended_text,
      endedIso: s.ended_iso,
      serviceName: s.service_name,
      inputs: edges.flatMap((e) =>
        e.input !== undefined && e.output === undefined
          ? [mention(e.input)]
          : [],
      ),
      outputs: edges.flatMap((e) =>
        e.output !== undefined && e.input === undefined
          ? [mention(e.output)]
          : [],
      ),
      pairs: edges.flatMap((e) =>
        e.input !== undefined && e.output !== undefined
          ? [{ input: mention(e.input), output: mention(e.output) }]
          : [],
      ),
    };
  };
  const graphSteps = [
    ...steps.map((s) =>
      graphStepOf(
        s,
        artifacts.get(s.id),
        s.step_name,
        parents.get(`${s.trace_id}/${s.span_id}`) ?? null,
        false,
      ),
    ),
    // A writer with no step above it has no node to give its records to: it is left out.
    ...writers.flatMap((w) => {
      const above = writerParents.get(`${w.trace_id}/${w.span_id}`) ?? null;
      const name =
        above === null ? undefined : nameOfStep.get(`${w.trace_id}/${above}`);
      return name === undefined
        ? []
        : [graphStepOf(w, writerArtifacts.get(w.id), name, above, true)];
    }),
  ];
  return {
    model: buildRunModel(graphSteps),
    truncated: truncated || allWriters.length > MAX_RUN_STEPS,
  };
}

/** The step graph of the run `runRef`; null when the environment has no such run. */
export async function readRunGraph(
  tx: Tx,
  chain: LedgerContext,
  runRef: string,
): Promise<PipelineRunGraph | null> {
  const loaded = await loadRunModel(tx, chain, runRef);
  return loaded === null
    ? null
    : { ...loaded.model.graph, truncated: loaded.truncated };
}

/** Position of a page of items: kind, ref and version key of the last item of the page before. */
const itemCursor = z.tuple([z.string(), z.string(), z.string()]);

/** A page of the items of the run `runRef` and its kinds; null when the environment has no such run. */
export async function readRunItems(
  tx: Tx,
  chain: LedgerContext,
  runRef: string,
  query: Omit<RunItemsQuery, "environmentId" | "runRef">,
): Promise<RunItemsPage | null> {
  const loaded = await loadRunModel(tx, chain, runRef);
  if (loaded === null) return null;
  const { model } = loaded;
  let after: [string, string, string] | null = null;
  if (query.cursor !== undefined) {
    const parsed = itemCursor.safeParse(decodeJsonCursor(query.cursor));
    if (!parsed.success) throw validation([], "Invalid cursor");
    after = parsed.data;
  }
  const page = itemsPage(model, {
    kind: query.kind,
    edge: query.edge,
    step: query.step,
    after,
    limit: query.limit,
  });
  return {
    kinds: runKinds(model),
    truncated: loaded.truncated,
    items: page.items,
    nextCursor: page.next === null ? null : encodeJsonCursor(page.next),
  };
}

/** The path of one item inside the run `runRef`; throws NOT_FOUND when the run or the item is not there. */
export async function readRunItemPath(
  tx: Tx,
  chain: LedgerContext,
  runRef: string,
  query: Omit<RunItemPathQuery, "environmentId" | "runRef">,
): Promise<RunItemPath> {
  const loaded = await loadRunModel(tx, chain, runRef);
  if (loaded === null) throw notFound("Run not found");
  const path = itemPath(
    loaded.model,
    { kind: query.kind, ref: query.ref, version: query.version ?? null },
    MAX_PATH_ITEMS,
  );
  if (path === null) throw notFound("Item not found");
  return {
    ...path,
    truncated: path.truncated || loaded.truncated,
    executions: path.executions.map((e) => ({
      ...e,
      span: spanLinkOf(chain.environmentId, e.traceId, e.spanId),
    })),
  };
}
