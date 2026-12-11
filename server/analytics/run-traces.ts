/**
 * Which run a span belongs to. Baggage is optional across services, so a downstream worker's spans
 * (an `ingest.*` or `data.write` span included) often carry no `ctxflow.pipeline.id`. A run is
 * therefore resolved per trace: the traces of a run are the traces with a span that carries its
 * mark (`span_pipeline_idx`, index only), and a span of such a trace belongs to the run the labeller
 * gives it (`labelTrace`, the `run` dimension). Narrow first (the traces), then label.
 */
import { sql, type SQL } from "drizzle-orm";
import { z } from "zod";
import type { LedgerContext } from "../ledger";
import type { TenantTx } from "../utils/tenant";
import { chainSql, inList } from "./step-lineage";
import { labelTraces, MAX_TRACES_PER_LOAD } from "./trace-labels";

/** `select trace_id` of the traces that hold a span of the runs `runs` (a sub-select for `trace_id in`). */
export function tracesOfRunsSql(
  chain: LedgerContext,
  runs: readonly string[],
): SQL {
  return sql`select t.trace_id from span t where ${chainSql("t", chain)} and t.pipeline_ref in ${inList(runs)}`;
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
  const rows = refRows.parse(
    await tx.execute(sql`
      select trace_id, array_agg(distinct pipeline_ref) as refs from span
      where ${chainSql("span", chain)} and trace_id in ${inList(unique)} and pipeline_ref is not null
      group by trace_id`),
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
