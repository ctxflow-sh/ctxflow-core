import { asc, desc, inArray, and } from "drizzle-orm";
import { span } from "../db/schema";
import type { LedgerContext } from "../ledger";
import { labelTrace, type LabelSpan, type TraceLabels } from "../trace/label";
import type { TenantTx } from "../utils/tenant";
import { inChain } from "./slice";

/** Most traces one `loadTraceSpans` call reads: the callers narrow to a page first. */
export const MAX_TRACES_PER_LOAD = 500;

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

/** A span as `loadTraceSpans` returns it: the columns of `labelTrace` plus the agent key. */
export type LoadedSpan = LabelSpan & { agentKey: string | null };

/** A trace with its latest span versions and the labels the per-trace rules give them. */
export interface LabeledTrace {
  traceId: string;
  spans: LoadedSpan[];
  labels: TraceLabels;
  /** Id of the agent of a span (`agent_name`, else `agent_key`); null when it names none. */
  agentOf: (spanId: string) => string | null;
}

/**
 * The latest version of every span of these traces, by trace id. Run it on a page that is already
 * narrowed (a few traces by id), never on a window: it reads all the spans of each trace, through
 * `span_identity_idx`. A trace with no span is absent from the map.
 */
export async function loadTraceSpans(
  tx: TenantTx,
  chain: LedgerContext,
  traceIds: readonly string[],
): Promise<Map<string, LoadedSpan[]>> {
  const out = new Map<string, LoadedSpan[]>();
  if (traceIds.length === 0) return out;
  if (traceIds.length > MAX_TRACES_PER_LOAD) {
    throw new Error(`loadTraceSpans: more than ${MAX_TRACES_PER_LOAD} traces`);
  }
  const rows = await tx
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
  tx: TenantTx,
  chain: LedgerContext,
  traceIds: readonly string[],
): Promise<Map<string, LabeledTrace>> {
  const loaded = await loadTraceSpans(tx, chain, traceIds);
  const out = new Map<string, LabeledTrace>();
  for (const [traceId, spans] of loaded) {
    const byId = new Map(spans.map((s) => [s.spanId, s]));
    out.set(traceId, {
      traceId,
      spans,
      labels: labelTrace(spans),
      agentOf: (spanId) => {
        const s = byId.get(spanId);
        return s?.agentName ?? s?.agentKey ?? null;
      },
    });
  }
  return out;
}
