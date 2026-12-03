/**
 * Pipeline runs (7-3): the list, the detail of one run with its steps, and the step context of a turn.
 * A run is a `pipeline` the application declared or the steps of a trace with none (view
 * `pipeline_run_list`). Reads derived tables only; holds no content. Every query pins the chain key.
 */
import { and, inArray, sql, type SQL } from "drizzle-orm";
import { z } from "zod";
import type { TurnStepContext } from "#shared/agent-read";
import {
  MAX_RUN_CHILDREN,
  MAX_RUN_STEPS,
  MAX_STEP_CALLS,
  MAX_STEP_NOT_THROUGH,
  RUN_STEP_NAMES_SHOWN,
  type ArtifactCount,
  type NotThroughInput,
  type PipelineRunDetail,
  type PipelineRunPage,
  type PipelineRunSummary,
  type PipelinesQuery,
  type StepView,
} from "#shared/pipelines";
import { callOperation } from "../db/schema";
import type { LedgerContext } from "../ledger";
import { decodeJsonCursor, validCursorTime } from "../utils/page";
import type { TenantTx } from "../utils/tenant";
import { inList } from "./display-facts";
import { inChain } from "./slice";
import { operationViews } from "./turn-operations";

const runRows = z.array(
  z.object({
    run_ref: z.string(),
    kind: z.enum(["declared", "trace"]),
    name: z.string().nullable(),
    parent_ref: z.string().nullable(),
    parent_name: z.string().nullable(),
    started_at: z.string(),
    started_at_iso: z.string(),
    ended_at: z.string().nullable(),
    open: z.boolean(),
    status: z.enum(["ok", "failed"]),
    step_count: z.number(),
    failed_steps: z.number(),
    trace_count: z.number(),
    not_through: z.number(),
  }),
);

/** `<alias>.tenant_id = ... and project_id = ... and environment_id = ...`: the chain key of a table of the statement. */
export function chainSql(alias: string, chain: LedgerContext): SQL {
  const a = sql.raw(alias);
  return sql`${a}.tenant_id = ${chain.tenantId} and ${a}.project_id = ${chain.projectId} and ${a}.environment_id = ${chain.environmentId}`;
}

/** `array[1, null, 3]::bigint[]` of ids, null for an unknown version, as parameters. */
export const arraySql = (values: readonly (number | null)[]): SQL =>
  sql`array[${sql.join(
    values.map((v) => (v === null ? sql`null::bigint` : sql`${v}::bigint`)),
    sql`, `,
  )}]::bigint[]`;

/** True when the environment has at least one step: a client with none is not instrumented (P8). */
export async function isInstrumented(
  tx: TenantTx,
  chain: LedgerContext,
): Promise<boolean> {
  const rows = z
    .array(z.object({ found: z.boolean() }))
    .parse(
      await tx.execute(
        sql`select exists (select 1 from step s where ${chainSql("s", chain)}) as found`,
      ),
    );
  return rows[0]?.found === true;
}

const RUN_COLUMNS = sql`p.run_ref, p.kind, p.name, p.parent_ref, p.parent_name, p.started_at::text as started_at,
  to_char(p.started_at at time zone 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.MS"Z"') as started_at_iso,
  to_char(p.ended_at at time zone 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.MS"Z"') as ended_at,
  p.open, p.status, p.step_count::int as step_count, p.failed_steps::int as failed_steps,
  p.trace_count::int as trace_count,
  (coalesce(d.n, 0) + coalesce(t.n, 0))::int as not_through`;

/**
 * The runs `page` selects (rows of `pipeline_run_list` as `r`, already filtered and limited) with the
 * inputs of their failed steps that did not get through (7-4, `step_omission`): one aggregate per kind of
 * run, left-joined, over the steps of the page only. A declared run joins by pipeline, a run of a
 * trace by trace; no run has a subquery of its own. `order` is the order of the output.
 */
function runsWithNotThrough(chain: LedgerContext, page: SQL, order: SQL): SQL {
  const entry = sql`count(distinct o.input_artifact_id::text || ':' || coalesce(o.input_version_id::text, ''))::int`;
  return sql`
    with p as materialized (${page})
    select ${RUN_COLUMNS}
    from p
    left join (
      select o.pipeline_id, ${entry} as n
      from step_omission o
      where ${chainSql("o", chain)} and o.pipeline_id in (select pipeline_id from p)
      group by o.pipeline_id) d on d.pipeline_id = p.pipeline_id
    left join (
      select o.trace_ref, ${entry} as n
      from step_omission o
      where ${chainSql("o", chain)} and o.pipeline_id is null
        and o.trace_ref in (select trace_ref from p)
      group by o.trace_ref) t on t.trace_ref = p.trace_ref
    order by ${order}`;
}

/** Distinct step names of each run by first start, at most `RUN_STEP_NAMES_SHOWN`, and how many there are. */
async function stepNamesOf(
  tx: TenantTx,
  chain: LedgerContext,
  refs: readonly string[],
): Promise<Map<string, { names: string[]; count: number }>> {
  const out = new Map<string, { names: string[]; count: number }>();
  if (refs.length === 0) return out;
  const rows = z
    .array(z.object({ run_ref: z.string(), name: z.string() }))
    .parse(
      await tx.execute(sql`
        select coalesce(p.ref, s.trace_ref) as run_ref, s.name
        from step s
        left join pipeline p on p.tenant_id = s.tenant_id and p.project_id = s.project_id
                            and p.environment_id = s.environment_id and p.id = s.pipeline_id
        where ${chainSql("s", chain)}
          and (p.ref in ${inList(refs)} or (s.pipeline_id is null and s.trace_ref in ${inList(refs)}))
        group by 1, 2
        order by min(s.started_at), s.name`),
    );
  for (const r of rows) {
    const known = out.get(r.run_ref) ?? { names: [], count: 0 };
    if (known.names.length < RUN_STEP_NAMES_SHOWN) known.names.push(r.name);
    known.count += 1;
    out.set(r.run_ref, known);
  }
  return out;
}

function summaryOf(
  r: z.infer<typeof runRows>[number],
  names: Map<string, { names: string[]; count: number }>,
): PipelineRunSummary {
  const step = names.get(r.run_ref);
  return {
    ref: r.run_ref,
    kind: r.kind,
    name: r.name,
    parentRef: r.parent_ref,
    parentName: r.parent_name,
    startedAt: r.started_at_iso,
    endedAt: r.ended_at,
    open: r.open,
    status: r.status,
    stepCount: r.step_count,
    failedSteps: r.failed_steps,
    traceCount: r.trace_count,
    stepNames: step?.names ?? [],
    stepNameCount: step?.count ?? 0,
    notThrough: r.not_through,
  };
}

/** A run ref: the 22 base64url characters of `pipeline.ref`, or the 32 hex characters of a trace id. */
const RUN_REF = /^(?:[A-Za-z0-9_-]{22}|[0-9a-f]{32})$/;

/** Keyset position of a page of runs: the exact start time (text, microseconds) and the ref of the last one. */
function decodeRunCursor(cursor: string): { startedAt: string; ref: string } {
  const [startedAt, ref] = decodeJsonCursor(cursor);
  if (
    typeof startedAt !== "string" ||
    typeof ref !== "string" ||
    !RUN_REF.test(ref) ||
    !validCursorTime(startedAt)
  ) {
    throw createError({ statusCode: 400, statusMessage: "Invalid cursor" });
  }
  return { startedAt, ref };
}

/** The runs of the environment, newest first (keyset on start time, ref), by start time in `from` .. `to`. */
export async function listRuns(
  tx: TenantTx,
  chain: LedgerContext,
  query: PipelinesQuery,
): Promise<PipelineRunPage> {
  const after =
    query.cursor === undefined ? null : decodeRunCursor(query.cursor);
  const [rows, instrumented] = await Promise.all([
    tx.execute(
      runsWithNotThrough(
        chain,
        sql`
          select r.* from pipeline_run_list r
          where ${chainSql("r", chain)}
            ${query.status === undefined ? sql`` : sql`and r.status = ${query.status}`}
            ${query.from === undefined ? sql`` : sql`and r.started_at >= ${query.from}::timestamptz`}
            ${query.to === undefined ? sql`` : sql`and r.started_at < ${query.to}::timestamptz`}
            ${after === null ? sql`` : sql`and (r.started_at, r.run_ref) < (${after.startedAt}::timestamptz, ${after.ref})`}
          order by r.started_at desc, r.run_ref desc
          limit ${query.limit + 1}`,
        sql`p.started_at desc, p.run_ref desc`,
      ),
    ),
    isInstrumented(tx, chain),
  ]);
  const found = runRows.parse(rows);
  const page = found.slice(0, query.limit);
  const names = await stepNamesOf(
    tx,
    chain,
    page.map((r) => r.run_ref),
  );
  const last = page.at(-1);
  return {
    items: page.map((r) => summaryOf(r, names)),
    nextCursor:
      found.length > query.limit && last !== undefined
        ? Buffer.from(JSON.stringify([last.started_at, last.run_ref])).toString(
            "base64url",
          )
        : null,
    instrumented,
  };
}

/** The columns of a `step` row as the reads select them (times as ISO text, `superseded` from `step_superseded`). */
export const stepRowShape = z.object({
  id: z.coerce.number(),
  trace_ref: z.string(),
  span_ref: z.string(),
  name: z.string(),
  status: z.enum(["ok", "failed"]),
  attempt: z.number().nullable(),
  started_at: z.string(),
  ended_at: z.string().nullable(),
  service_name: z.string().nullable(),
  declared: z.record(z.string(), z.unknown()).nullable(),
  superseded: z.boolean(),
});

const stepRows = z.array(
  stepRowShape.extend({ parent_span_ref: z.string().nullable() }),
);

/** SQL of a time column as ISO 8601 text with milliseconds, UTC (`column` is a fixed name of the statement, never input). */
export const ISO = (column: string) =>
  sql.raw(
    `to_char(${column} at time zone 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.MS"Z"')`,
  );

/** The declared keys of a step that are text (the contract carries text only). */
export function declaredText(
  declared: Record<string, unknown> | null,
): Record<string, string> {
  return Object.fromEntries(
    Object.entries(declared ?? {}).flatMap(([key, value]) =>
      typeof value === "string" ? [[key, value] as const] : [],
    ),
  );
}

/** Counts of artifacts by kind on each side of each step, and the inputs each step dropped. */
async function stepEdgeFacts(
  tx: TenantTx,
  chain: LedgerContext,
  stepIds: readonly number[],
): Promise<{
  inputs: Map<number, ArtifactCount[]>;
  outputs: Map<number, ArtifactCount[]>;
  discarded: Map<number, number>;
}> {
  const inputs = new Map<number, ArtifactCount[]>();
  const outputs = new Map<number, ArtifactCount[]>();
  const discarded = new Map<number, number>();
  if (stepIds.length === 0) return { inputs, outputs, discarded };
  const [counts, drops] = await Promise.all([
    tx.execute(sql`
      select r.step_id, case when r.output_artifact_id is null then 'in' else 'out' end as side,
             coalesce(a.kind, '') as kind, count(*)::int as n
      from artifact_edge_resolved r
      left join artifact a on a.tenant_id = r.tenant_id and a.project_id = r.project_id
                          and a.environment_id = r.environment_id
                          and a.id = coalesce(r.input_artifact_id, r.output_artifact_id)
      where ${chainSql("r", chain)} and r.step_id in ${inList(stepIds)}
        and (r.input_artifact_id is null or r.output_artifact_id is null)
      group by 1, 2, 3
      order by 1, 2, 3`),
    tx.execute(sql`
      select e.step_id, count(*)::int as n
      from artifact_edge e
      where ${chainSql("e", chain)} and e.step_id in ${inList(stepIds)}
        and e.output_version_id is null and e.input_version_id is not null
        and exists (select 1 from artifact_edge p where ${chainSql("p", chain)} and p.step_id = e.step_id
                      and p.input_version_id is not null and p.output_version_id is not null)
        and not exists (select 1 from artifact_edge o where ${chainSql("o", chain)} and o.step_id = e.step_id
                          and o.input_version_id is null and o.output_version_id is not null
                          and not exists (select 1 from artifact_edge p2 where ${chainSql("p2", chain)}
                                and p2.step_id = e.step_id and p2.output_version_id = o.output_version_id
                                and p2.input_version_id is not null))
        and not exists (select 1 from artifact_edge p3 where ${chainSql("p3", chain)} and p3.step_id = e.step_id
                          and p3.input_version_id = e.input_version_id and p3.output_version_id is not null)
      group by 1`),
  ]);
  for (const r of z
    .array(
      z.object({
        step_id: z.coerce.number(),
        side: z.enum(["in", "out"]),
        kind: z.string(),
        n: z.number(),
      }),
    )
    .parse(counts)) {
    const into = r.side === "in" ? inputs : outputs;
    into.set(r.step_id, [
      ...(into.get(r.step_id) ?? []),
      { kind: r.kind, count: r.n },
    ]);
  }
  for (const r of z
    .array(z.object({ step_id: z.coerce.number(), n: z.number() }))
    .parse(drops)) {
    discarded.set(r.step_id, r.n);
  }
  return { inputs, outputs, discarded };
}

/** Turns of the agents that ran inside each step, by `trace/span` of the step. */
async function stepTurns(
  tx: TenantTx,
  chain: LedgerContext,
  steps: readonly { trace_ref: string; span_ref: string }[],
): Promise<Map<string, StepView["turns"]>> {
  const out = new Map<string, StepView["turns"]>();
  if (steps.length === 0) return out;
  const rows = z
    .array(
      z.object({
        trace_id: z.string(),
        step_span_ref: z.string(),
        ref: z.string(),
        seq: z.number().nullable(),
        agent_name: z.string().nullable(),
      }),
    )
    .parse(
      await tx.execute(sql`
        select t.trace_id, t.step_span_ref, t.ref, t.seq, coalesce(a.name, a.service_name) as agent_name
        from turn t
        left join agent a on a.tenant_id = t.tenant_id and a.project_id = t.project_id
                         and a.environment_id = t.environment_id and a.id = t.agent_id
        where ${chainSql("t", chain)}
          and t.trace_id in ${inList([...new Set(steps.map((s) => s.trace_ref))])}
          and t.step_span_ref in ${inList([...new Set(steps.map((s) => s.span_ref))])}
        order by t.started_at nulls last, t.id`),
    );
  for (const r of rows) {
    const key = `${r.trace_id}/${r.step_span_ref}`;
    out.set(key, [
      ...(out.get(key) ?? []),
      { ref: r.ref, seq: r.seq, agentName: r.agent_name },
    ]);
  }
  return out;
}

/** HTTP, database and MCP calls that ran in a step and belong to no turn, by `trace/span` of the step. */
async function stepCalls(
  tx: TenantTx,
  chain: LedgerContext,
  steps: readonly { trace_ref: string; span_ref: string }[],
): Promise<Map<string, { calls: StepView["calls"]; truncated: boolean }>> {
  const out = new Map<
    string,
    { calls: StepView["calls"]; truncated: boolean }
  >();
  if (steps.length === 0) return out;
  const ids = z.array(z.object({ id: z.coerce.number() })).parse(
    await tx.execute(sql`
        select id from (
          select c.id, row_number() over (partition by c.trace_ref, c.step_span_ref order by c.started_at, c.id) as rn
          from call_operation c
          where ${chainSql("c", chain)} and c.turn_id is null and not c.model_transport and not c.mcp_transport
            and c.trace_ref in ${inList([...new Set(steps.map((s) => s.trace_ref))])}
            and c.step_span_ref in ${inList([...new Set(steps.map((s) => s.span_ref))])}
        ) x
        where rn <= ${MAX_STEP_CALLS + 1}`),
  );
  if (ids.length === 0) return out;
  const rows = await tx
    .select()
    .from(callOperation)
    .where(
      and(
        ...inChain(callOperation, chain),
        inArray(
          callOperation.id,
          ids.map((r) => r.id),
        ),
      ),
    );
  const wanted = new Set(steps.map((s) => `${s.trace_ref}/${s.span_ref}`));
  for (const { view, row } of operationViews(rows)) {
    const key = `${row.traceRef}/${row.stepSpanRef}`;
    if (!wanted.has(key)) continue;
    const known = out.get(key) ?? { calls: [], truncated: false };
    if (known.calls.length >= MAX_STEP_CALLS) known.truncated = true;
    else known.calls.push(view);
    out.set(key, known);
  }
  return out;
}

/**
 * The inputs each failed step did not get through (`step_omission`): at most `MAX_STEP_NOT_THROUGH` by
 * kind and id, and how many there are. An input is the artifact and its version, never its content.
 */
async function stepNotThrough(
  tx: TenantTx,
  chain: LedgerContext,
  stepIds: readonly number[],
): Promise<Map<number, { inputs: NotThroughInput[]; count: number }>> {
  const out = new Map<number, { inputs: NotThroughInput[]; count: number }>();
  if (stepIds.length === 0) return out;
  const rows = z
    .array(
      z.object({
        step_id: z.coerce.number(),
        kind: z.string(),
        artifact_ref: z.string(),
        version_label: z.string().nullable(),
        total: z.number(),
      }),
    )
    .parse(
      await tx.execute(sql`
        select x.step_id, a.kind, a.artifact_ref, v.version_label, x.total
        from (
          select o.step_id, o.input_artifact_id, o.input_version_id,
                 row_number() over (partition by o.step_id order by o.input_artifact_id, o.input_version_id nulls first) as rn,
                 count(*) over (partition by o.step_id)::int as total
          from (select distinct step_id, input_artifact_id, input_version_id
                from step_omission o
                where ${chainSql("o", chain)} and o.step_id in ${inList(stepIds)}) o
        ) x
        join artifact a on ${chainSql("a", chain)} and a.id = x.input_artifact_id
        left join artifact_version v on ${chainSql("v", chain)} and v.id = x.input_version_id
        where x.rn <= ${MAX_STEP_NOT_THROUGH}
        order by x.step_id, x.rn`),
    );
  for (const r of rows) {
    const known = out.get(r.step_id) ?? { inputs: [], count: r.total };
    known.inputs.push({
      kind: r.kind,
      ref: r.artifact_ref,
      versionLabel: r.version_label,
    });
    out.set(r.step_id, known);
  }
  return out;
}

/** The steps of a run, oldest first, one past the cap so the caller can tell it cut them. */
async function runStepRows(
  tx: TenantTx,
  chain: LedgerContext,
  kind: "declared" | "trace",
  runRef: string,
): Promise<z.infer<typeof stepRows>> {
  return stepRows.parse(
    await tx.execute(
      sql`
      select s.id, s.trace_ref, s.span_ref, s.name, s.status, s.attempt, ${ISO("s.started_at")} as started_at,
             ${ISO("s.ended_at")} as ended_at, s.service_name, s.parent_span_ref, s.declared,
             (sup.step_id is not null) as superseded
      from step s
      left join pipeline p on p.tenant_id = s.tenant_id and p.project_id = s.project_id
                          and p.environment_id = s.environment_id and p.id = s.pipeline_id
      left join step_superseded sup on sup.tenant_id = s.tenant_id and sup.project_id = s.project_id
                                   and sup.environment_id = s.environment_id and sup.step_id = s.id
      where ${chainSql("s", chain)}
        and ${kind === "declared" ? sql`p.ref = ${runRef}` : sql`s.pipeline_id is null and s.trace_ref = ${runRef}`}
      order by s.started_at, s.span_ref
      limit ${MAX_RUN_STEPS + 1}`,
    ),
  );
}

/** The run `runRef` with its children and steps; null when the environment has no such run. */
export async function readRun(
  tx: TenantTx,
  chain: LedgerContext,
  runRef: string,
): Promise<PipelineRunDetail | null> {
  const found = runRows.parse(
    await tx.execute(
      runsWithNotThrough(
        chain,
        sql`select r.* from pipeline_run_list r
            where ${chainSql("r", chain)} and r.run_ref = ${runRef}`,
        sql`p.run_ref`,
      ),
    ),
  );
  const run = found[0];
  if (run === undefined) return null;
  const [childRows, allSteps] = await Promise.all([
    tx.execute(
      runsWithNotThrough(
        chain,
        sql`select r.* from pipeline_run_list r
            where ${chainSql("r", chain)} and r.parent_ref = ${runRef}
            order by r.started_at, r.run_ref
            limit ${MAX_RUN_CHILDREN}`,
        sql`p.started_at, p.run_ref`,
      ),
    ),
    runStepRows(tx, chain, run.kind, runRef),
  ]);
  const children = runRows.parse(childRows);
  const steps = allSteps.slice(0, MAX_RUN_STEPS);
  const [names, facts, turns, calls, notThrough] = await Promise.all([
    stepNamesOf(tx, chain, [runRef, ...children.map((c) => c.run_ref)]),
    stepEdgeFacts(
      tx,
      chain,
      steps.map((s) => s.id),
    ),
    stepTurns(tx, chain, steps),
    stepCalls(tx, chain, steps),
    stepNotThrough(
      tx,
      chain,
      steps.map((s) => s.id),
    ),
  ]);
  return {
    ...summaryOf(run, names),
    children: children.map((c) => summaryOf(c, names)),
    stepsTruncated: allSteps.length > MAX_RUN_STEPS,
    steps: steps.map((s): StepView => {
      const key = `${s.trace_ref}/${s.span_ref}`;
      return {
        name: s.name,
        status: s.status,
        superseded: s.superseded,
        attempt: s.attempt,
        startedAt: s.started_at,
        endedAt: s.ended_at,
        serviceName: s.service_name,
        runRef,
        traceId: s.trace_ref,
        spanId: s.span_ref,
        declared: declaredText(s.declared),
        parentSpanRef: s.parent_span_ref,
        inputs: facts.inputs.get(s.id) ?? [],
        outputs: facts.outputs.get(s.id) ?? [],
        discarded: facts.discarded.get(s.id) ?? 0,
        turns: turns.get(key) ?? [],
        calls: calls.get(key)?.calls ?? [],
        callsTruncated: calls.get(key)?.truncated ?? false,
        notThrough: notThrough.get(s.id)?.inputs ?? [],
        notThroughCount: notThrough.get(s.id)?.count ?? 0,
      };
    }),
  };
}

/**
 * The step a turn runs in: its name and status, and the run page it belongs to (null when it has none).
 * `stepSpanRef` is `turn.step_span_ref`; the step is found by `(trace, span)` inside the chain key.
 */
export async function stepContextOf(
  tx: TenantTx,
  chain: LedgerContext,
  traceId: string,
  stepSpanRef: string,
): Promise<TurnStepContext | null> {
  const rows = z
    .array(
      z.object({
        name: z.string(),
        status: z.enum(["ok", "failed"]),
        attempt: z.number().nullable(),
        run_ref: z.string().nullable(),
        run_name: z.string().nullable(),
      }),
    )
    .parse(
      await tx.execute(sql`
        select s.name, s.status, s.attempt,
               case when p.id is not null then p.ref
                    when not exists (select 1 from step x where ${chainSql("x", chain)}
                                       and x.trace_ref = s.trace_ref and x.pipeline_id is not null)
                      then s.trace_ref end as run_ref,
               p.name as run_name
        from step s
        left join pipeline p on p.tenant_id = s.tenant_id and p.project_id = s.project_id
                            and p.environment_id = s.environment_id and p.id = s.pipeline_id
        where ${chainSql("s", chain)} and s.trace_ref = ${traceId} and s.span_ref = ${stepSpanRef}`),
    );
  const s = rows[0];
  return s === undefined
    ? null
    : {
        runRef: s.run_ref,
        runName: s.run_name,
        stepName: s.name,
        stepStatus: s.status,
        attempt: s.attempt,
      };
}
