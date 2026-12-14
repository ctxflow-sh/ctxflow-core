import { asc, desc, inArray, and } from "drizzle-orm";
import { span } from "../db/schema";
import type { LedgerContext } from "../ledger";
import { labelTrace, type LabelSpan, type TraceLabels } from "../trace/label";
import type { Tx, TenantTx } from "../utils/tenant";
import { inChain, queryable } from "./slice.repo";

/**
 * Most traces one `loadTraceSpans` call reads: the callers narrow to a page first. The worst case
 * is this many traces times the spans of the largest trace (a trace is 3-8 levels deep and about
 * 20-50 spans in the benchmark; 100 traces of 1000 spans each would be 100000 rows in memory).
 */
export const MAX_TRACES_PER_LOAD = 100;

/** The columns of `span` that `labelTrace` reads (type `LabelSpan`). */
const labelColumns = {
  traceId: span.traceId,
  spanId: span.spanId,
  parentSpanId: span.parentSpanId,
  startedAt: span.startedAt,
  endedAt: span.endedAt,
  status: span.status,
  conversationKey: span.conversationKey,
  endUserRef: span.endUserRef,
  pipelineRef: span.pipelineRef,
  stepName: span.stepName,
  stepKind: span.stepKind,
  turnKind: span.turnKind,
  toolName: span.toolName,
  toolKind: span.toolKind,
  agentName: span.agentName,
  agentKey: span.agentKey,
  llmOperation: span.llmOperation,
  llmModel: span.llmModel,
  llmTokensIn: span.llmTokensIn,
  llmTokensOut: span.llmTokensOut,
};

/** A trace with its latest span versions and the labels the per-trace rules give them. */
export interface LabeledTrace {
  traceId: string;
  spans: LabelSpan[];
  labels: TraceLabels;
}

/**
 * The latest version of every span of these traces, by trace id. Run it on a page that is already
 * narrowed (a few traces by id), never on a window: it reads all the spans of each trace, through
 * `span_identity_idx`. A trace with no span is absent from the map.
 */
async function loadTraceSpans(
  tx: Tx | TenantTx,
  chain: LedgerContext,
  traceIds: readonly string[],
): Promise<Map<string, LabelSpan[]>> {
  const out = new Map<string, LabelSpan[]>();
  if (traceIds.length === 0) return out;
  if (traceIds.length > MAX_TRACES_PER_LOAD) {
    throw new Error(`loadTraceSpans: more than ${MAX_TRACES_PER_LOAD} traces`);
  }
  const rows = await queryable(tx)
    .selectDistinctOn([span.traceId, span.spanId], labelColumns)
    .from(span)
    .where(and(...inChain(span, chain), inArray(span.traceId, [...traceIds])))
    .orderBy(asc(span.traceId), asc(span.spanId), desc(span.seq));
  for (const { traceId, ...row } of rows) {
    const list = out.get(traceId);
    if (list) list.push(row);
    else out.set(traceId, [row]);
  }
  return out;
}

/** `loadTraceSpans`, then `labelTrace` on each trace. Traces with no span are left out. */
export async function labelTraces(
  tx: Tx | TenantTx,
  chain: LedgerContext,
  traceIds: readonly string[],
): Promise<Map<string, LabeledTrace>> {
  const loaded = await loadTraceSpans(tx, chain, traceIds);
  const out = new Map<string, LabeledTrace>();
  for (const [traceId, spans] of loaded) {
    out.set(traceId, { traceId, spans, labels: labelTrace(spans) });
  }
  return out;
}
