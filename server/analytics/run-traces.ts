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
import type { LedgerContext } from "../ledger";
import type { TenantTx } from "../utils/tenant";
import { chainFilter } from "../trace/sql";
import { inList } from "./step-lineage";
import { labelTraces, MAX_TRACES_PER_LOAD } from "./trace-labels";

/** `select trace_id` of the traces that hold a span of the runs `runs` (a sub-select for `trace_id in`). */
export function tracesOfRunsSql(
  chain: LedgerContext,
  runs: readonly string[],
): SQL {
  return sql`select t.trace_id from span t where ${chainFilter("t", chain)} and t.pipeline_ref in ${inList(runs)}`;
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
  tx: TenantTx,
  chain: LedgerContext,
  traceIds: readonly string[],
): Promise<Map<string, RunOfSpan>> {
  const out = new Map<string, RunOfSpan>();
  const unique = [...new Set(traceIds)];
  if (unique.length === 0) return out;
  // One probe of `span_identity_idx` per trace (a lateral join, not an `in` list: a long list can
  // flip the plan to a scan of every marked span of the environment); the latest version of each span.
  const rows = refRows.parse(
    await tx.execute(sql`
      select u.trace_id, array_agg(distinct v.pipeline_ref) as refs
      from unnest(${sql.param(unique)}::text[]) as u(trace_id)
      cross join lateral (
        select latest.pipeline_ref from (
          select distinct on (s.span_id) s.pipeline_ref from span s
          where ${chainFilter("s", chain)} and s.trace_id = u.trace_id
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
