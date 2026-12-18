/**
 * Which run a span belongs to. Baggage is optional across services, so a downstream worker's spans
 * (an `ingest.*` or `data.write` span included) often carry no `ctxflow.pipeline.id`. A run is
 * therefore resolved per trace: the traces of a run are the traces with a span that carries its
 * mark (`span_pipeline_idx`, index only), and a span of such a trace belongs to the run the labeller
 * gives it (`labelTrace`, the `run` dimension). Narrow first (the traces), then label.
 *
 * The rules, per trace: a span with a mark is that run (rule 0); an unmarked span of a trace with one
 * run value is that run (rule 1); in a trace with several run values it takes the innermost marked
 * span that contains it in time (rule 2); one that no marked span contains has no run (rule 3): an unmarked span that starts after
 * every marked span has ended, or whose containers overlap without nesting and have different values.
 */
import { sql, type SQL } from "drizzle-orm";
import { z } from "zod";
import type { PipelineRunError } from "#shared/pipelines";
import type { LedgerContext } from "../ledger";
import { dbOf, type Tx } from "../utils/tenant";
import { PIPELINE_ID } from "../semconv/generated";
import { spanLinkOf } from "../trace/refs";
import { chainFilter, spanChainFilter, latestSpan } from "../trace/trace.repo";
import { inList } from "./slice.repo";
import { labelTraces, MAX_TRACES_PER_LOAD } from "./trace-labels.repo";

/** `select trace_id` of the traces that hold a span of the runs `runs` (a sub-select for `trace_id in`). */
export function tracesOfRunsSql(
  chain: LedgerContext,
  runs: readonly string[],
): SQL {
  return sql`select t.trace_id from span t where ${spanChainFilter("t", chain)} and t.pipeline_ref in ${inList(runs)}`;
}

/** The run of a span of one trace: its own mark, else the one the labeller gives it; null when none. */
export type RunOfSpan = (spanId: string) => string | null;

const refRows = z.array(
  z.object({ trace_id: z.string(), refs: z.array(z.string()) }),
);

/**
 * The run of each span of `traceIds`, by trace. A trace with one run value is that run for all its
 * spans (rule 1); a trace with several is labelled (`labelTraces`, in batches); one with none has no
 * run.
 */
export async function runOfSpans(
  tx: Tx,
  chain: LedgerContext,
  traceIds: readonly string[],
): Promise<Map<string, RunOfSpan>> {
  const out = new Map<string, RunOfSpan>();
  const unique = [...new Set(traceIds)];
  if (unique.length === 0) return out;
  // One probe of `span_identity_idx` per trace (a lateral join, not an `in` list: a long list can
  // flip the plan to a scan of every marked span of the environment); the latest version of each span.
  const rows = refRows.parse(
    await dbOf(tx).execute(sql`
      select u.trace_id, array_agg(distinct v.pipeline_ref) as refs
      from unnest(${sql.param(unique)}::text[]) as u(trace_id)
      cross join lateral (
        select latest.pipeline_ref from (
          select distinct on (s.span_id) s.pipeline_ref from span s
          where ${spanChainFilter("s", chain)} and s.trace_id = u.trace_id
          order by s.span_id, s.seq desc nulls last) latest
        where latest.pipeline_ref is not null) v
      group by u.trace_id`),
  );
  const many: string[] = [];
  const marked = new Set(rows.map((r) => r.trace_id));
  for (const r of rows) {
    if (r.refs.length === 1) out.set(r.trace_id, () => r.refs[0] ?? null);
    else many.push(r.trace_id);
  }
  for (const id of unique) if (!marked.has(id)) out.set(id, () => null);
  for (let i = 0; i < many.length; i += MAX_TRACES_PER_LOAD) {
    const labeled = await labelTraces(
      tx,
      chain,
      many.slice(i, i + MAX_TRACES_PER_LOAD),
    );
    for (const [id, t] of labeled) {
      out.set(id, (spanId) => t.labels.spans.get(spanId)?.run.value ?? null);
    }
  }
  return out;
}

/** The rows with the run their trace gives to each span that carries no mark (`pipeline_ref` set), so that the retry rule can match them across spans of one run. */
export function withRun<
  T extends { trace_id: string; span_id: string; pipeline_ref: string | null },
>(rows: readonly T[], ofRun: ReadonlyMap<string, RunOfSpan>): T[] {
  return rows.map((r) => ({
    ...r,
    pipeline_ref: r.pipeline_ref ?? ofRun.get(r.trace_id)?.(r.span_id) ?? null,
  }));
}

/**
 * Run-level errors: an error raised in a `pipeline()` block outside any step. The SDK records it on
 * the span that was active, which has no run mark (it started before the block), and puts the run
 * on the `exception` event (`ctxflow.pipeline.id`). That event is the only link between the error
 * and its run, and it decides the status of the run in every reader. The rule lives here, in one
 * place: a run fails when a span in `error` status has an `exception` event whose `ctxflow.pipeline.id`
 * is the run. A later successful attempt of a step never takes it over: the error has no step
 * identity to retry. `f` is the span that holds the event (`ERROR_EVENTS_OF_SPAN` gives the events as `e`).
 */
const RUN_ERROR_SPAN = sql`f.status = 'error'`;

/**
 * `from span f` with its run-level error events `e`, one probe of `span_event_position_uq` per
 * span: a lateral join with a limit (a span has a handful of events), so that the planner never
 * scans `span_event`, which has no index on the chain key or the event attributes.
 */
const ERROR_EVENTS_OF_SPAN = (chain: LedgerContext, runs?: SQL): SQL => sql`
  cross join lateral (
    select e.attributes ->> ${PIPELINE_ID} as run, e.exception_type, e.exception_message, e.time, e.position
    from span_event e
    where e.span_id = f.id and ${chainFilter("e", chain)}
      and e.name = 'exception' and e.attributes ->> ${PIPELINE_ID} is not null
      ${runs === undefined ? sql`` : sql`and e.attributes ->> ${PIPELINE_ID} in ${runs}`}
    limit ${MAX_EVENTS_PER_SPAN}) e`;

/** Most spans in error of one trace the run-error read looks at. */
const MAX_ERROR_SPANS_PER_TRACE = 1000;

/** Most events of one span the run-error reads look at. */
const MAX_EVENTS_PER_SPAN = 100;

const runErrorRow = z.object({
  run: z.string(),
  type: z.string().nullable(),
  message: z.string().nullable(),
  time: z.string().nullable(),
  trace_id: z.string(),
  span_id: z.string(),
});

/**
 * The run-level errors of the runs `refs`, by run. Narrow first, per trace (the shape of
 * `runOfSpans`): the traces of the runs (`span_pipeline_idx`), then for each trace its spans in
 * error, latest version (`span_identity_idx`), then their events (`span_event_position_uq`), the
 * run filter inside the event probe. The cost follows the traces of the runs, never the error
 * spans of the environment. An error recorded outside every trace of its run is not found here.
 */
export async function runErrorsOf(
  tx: Tx,
  chain: LedgerContext,
  refs: readonly string[],
): Promise<Map<string, PipelineRunError[]>> {
  const out = new Map<string, PipelineRunError[]>();
  if (refs.length === 0) return out;
  const traces = z
    .array(z.object({ trace_id: z.string() }))
    .parse(
      await dbOf(tx).execute(
        sql`select distinct t.trace_id from span t where ${spanChainFilter("t", chain)} and t.pipeline_ref in ${inList(refs)}`,
      ),
    )
    .map((r) => r.trace_id);
  if (traces.length === 0) return out;
  const rows = z.array(runErrorRow).parse(
    await dbOf(tx).execute(sql`
      select e.run, e.exception_type as type, e.exception_message as message,
        e.time::text as time, f.trace_id, f.span_id
      from unnest(${sql.param(traces)}::text[]) as u(trace_id)
      cross join lateral (
        select f.id, f.trace_id, f.span_id from span f
        where ${spanChainFilter("f", chain)} and f.trace_id = u.trace_id and ${RUN_ERROR_SPAN}
          and ${latestSpan("f", chain)}
        limit ${MAX_ERROR_SPANS_PER_TRACE}) f
      ${ERROR_EVENTS_OF_SPAN(chain, inList(refs))}
      order by e.time nulls last, f.span_id, e.position`),
  );
  for (const r of rows) {
    out.set(r.run, [
      ...(out.get(r.run) ?? []),
      {
        type: r.type,
        message: r.message,
        time: r.time,
        span: spanLinkOf(chain.environmentId, r.trace_id, r.span_id),
      },
    ]);
  }
  return out;
}

/**
 * The runs with a run-level error on a span received in `[from, to)`: an upper bound for the
 * `failed` filter, the same rule as `runErrorsOf` (see `RUN_ERROR_SPAN`) read from the other end.
 * Narrow first: the spans in error of the window (`span_status_idx`), then their events. The window
 * is on the span that holds the error, which arrives with the run's other spans.
 */
export async function runsWithErrorEvents(
  tx: Tx,
  chain: LedgerContext,
  window: { from?: string; to?: string },
): Promise<string[]> {
  const bounds: SQL[] = [];
  if (window.from !== undefined) {
    bounds.push(sql`and f.received_at >= ${window.from}::timestamptz`);
  }
  if (window.to !== undefined) {
    bounds.push(sql`and f.received_at < ${window.to}::timestamptz`);
  }
  const rows = z.array(z.object({ run: z.string() })).parse(
    await dbOf(tx).execute(sql`
      select distinct e.run
      from span f ${ERROR_EVENTS_OF_SPAN(chain)}
      where ${spanChainFilter("f", chain)} and ${RUN_ERROR_SPAN} ${sql.join(bounds, sql.raw(" "))}`),
  );
  return rows.map((r) => r.run);
}
