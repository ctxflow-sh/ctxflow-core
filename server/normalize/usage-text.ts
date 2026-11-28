/**
 * Reads for the usage the core computes (`usage-core.ts`): the stored text of the traces of a
 * batch and the turns an SDK verdict already speaks for. Every query is scoped to one chain
 * (tenant, project and environment) and runs in the tenant transaction (RLS), so the text of
 * another environment or project is never read.
 */
import { and, eq, inArray, isNotNull, notInArray, sql } from "drizzle-orm";
import { spanText, usageAssessment, usageUnevaluated } from "../db/schema";
import { inChain } from "../analytics/slice";
import type { LedgerContext } from "../ledger";
import type { TenantTx } from "../utils/tenant";
import { CORE_USAGE_SPAN_REF } from "./usage-core";

/**
 * Keys of the text the scorer reads (the answer and the item texts; `usage-score/extract.ts`
 * names them). The ids and the rest of the span come from the ledger.
 */
const SCORED_TEXT_KEY =
  "^(output\\.value" +
  "|gen_ai\\.(output\\.messages|retrieval\\.documents)" +
  "|llm\\.output_messages\\.[0-9]+\\.message\\.(content|contents\\.[0-9]+\\.message_content\\.text)" +
  "|gen_ai\\.completion\\.[0-9]+\\.content" +
  "|(retrieval\\.documents|reranker\\.output_documents)\\.[0-9]+\\.document\\.content)$";

/** Traces per `IN` list. */
const SLICE = 1000;

function slices<T>(items: readonly T[]): T[][] {
  const out: T[][] = [];
  for (let i = 0; i < items.length; i += SLICE) {
    out.push(items.slice(i, i + SLICE));
  }
  return out;
}

/**
 * The live text (not expired, not over the span cap) the scorer reads, by trace, span and key.
 * A trace with no such text has no entry.
 */
export async function loadScoredText(
  tx: TenantTx,
  chain: LedgerContext,
  traceIds: readonly string[],
): Promise<Map<string, Map<string, Map<string, string>>>> {
  const out = new Map<string, Map<string, Map<string, string>>>();
  for (const part of slices(traceIds)) {
    const rows = await tx
      .select({
        traceId: spanText.traceId,
        spanId: spanText.spanId,
        key: spanText.key,
        value: spanText.value,
      })
      .from(spanText)
      .where(
        and(
          ...inChain(spanText, chain),
          inArray(spanText.traceId, part),
          eq(spanText.location, "span"),
          isNotNull(spanText.value),
          sql`${spanText.key} ~ ${SCORED_TEXT_KEY}`,
        ),
      );
    for (const { traceId, spanId, key, value } of rows) {
      if (value === null) continue;
      const bySpan = out.get(traceId) ?? new Map<string, Map<string, string>>();
      const texts = bySpan.get(spanId) ?? new Map<string, string>();
      texts.set(key, value);
      bySpan.set(spanId, texts);
      out.set(traceId, bySpan);
    }
  }
  return out;
}

/**
 * The turn traces among `turnTraces` that a stored row read from a span speaks for (a usage row
 * or a not-evaluated row of the SDK or the collector), leaving out the rows of `rebuilt`: those
 * source traces are rebuilt in the same batch, and their drafts say what they now yield.
 */
export async function loadTurnsWithVerdict(
  tx: TenantTx,
  chain: LedgerContext,
  turnTraces: readonly string[],
  rebuilt: readonly string[],
): Promise<Set<string>> {
  const found = new Set<string>();
  for (const part of slices(turnTraces)) {
    const assessed = await tx
      .selectDistinct({ turnTraceId: usageAssessment.turnTraceId })
      .from(usageAssessment)
      .where(
        and(
          ...inChain(usageAssessment, chain),
          inArray(usageAssessment.turnTraceId, part),
          sql`${usageAssessment.sourceSpanRef} <> ${CORE_USAGE_SPAN_REF}`,
          rebuilt.length === 0
            ? undefined
            : notInArray(usageAssessment.sourceTraceId, [...rebuilt]),
        ),
      );
    const unevaluated = await tx
      .selectDistinct({ turnTraceId: usageUnevaluated.turnTraceId })
      .from(usageUnevaluated)
      .where(
        and(
          ...inChain(usageUnevaluated, chain),
          inArray(usageUnevaluated.turnTraceId, part),
          rebuilt.length === 0
            ? undefined
            : notInArray(usageUnevaluated.sourceTraceId, [...rebuilt]),
        ),
      );
    for (const row of [...assessed, ...unevaluated]) found.add(row.turnTraceId);
  }
  return found;
}
