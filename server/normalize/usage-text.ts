/**
 * Reads for the usage the core computes (`usage-core.ts`): the stored text of a trace and the
 * turns a `ctxflow.usage` span already speaks for. Every query is scoped to one chain (tenant,
 * project and environment) and runs in the tenant transaction (RLS), so the text of another
 * environment or project is never read.
 *
 * Memory is bounded: the text is read one trace at a time, and at most
 * {@link MAX_TRACE_TEXT_BYTES} of one trace (in the order it arrived); a trace with more is
 * scored on what was read and reported as truncated.
 */
import { and, eq, inArray, notInArray, or, sql } from "drizzle-orm";
import {
  evidenceEvent,
  spanText,
  usageAssessment,
  usageUnevaluated,
} from "../db/schema";
import { CORE_USAGE_SPAN_REF } from "./usage-core";
import { inChain } from "../analytics/slice";
import { OMITTED_TEXT_KEY } from "../ingest/text";
import type { LedgerContext } from "../ledger";
import type { TenantTx } from "../utils/tenant";

/** Most bytes of scored text read for one trace. */
const MAX_TRACE_TEXT_BYTES = 8 * 1024 * 1024;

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
 * The rows that matter to the scorer: a scored key with a live text, or one the caps cut (its
 * value is null or short), or the marker of the texts a span left out.
 */
const SCORED_ROW = sql`(${spanText.key} ~ ${SCORED_TEXT_KEY} or ${spanText.key} = ${OMITTED_TEXT_KEY})
  and (${spanText.value} is not null or ${spanText.truncated} or ${spanText.key} = ${OMITTED_TEXT_KEY})`;

/** Bytes of scored text of each trace (as received); a trace without such text has no entry. */
export async function scoredTextSizes(
  tx: TenantTx,
  chain: LedgerContext,
  traceIds: readonly string[],
): Promise<Map<string, number>> {
  const out = new Map<string, number>();
  for (const part of slices(traceIds)) {
    const rows = await tx
      .select({
        traceId: spanText.traceId,
        bytes: sql<string>`coalesce(sum(${spanText.bytes}), 0)::text`,
      })
      .from(spanText)
      .where(
        and(
          ...inChain(spanText, chain),
          inArray(spanText.traceId, part),
          eq(spanText.location, "span"),
          SCORED_ROW,
        ),
      )
      .groupBy(spanText.traceId);
    for (const row of rows) out.set(row.traceId, Number(row.bytes));
  }
  return out;
}

/** The stored scored text of one trace, by span and key. */
export interface TraceText {
  spans: Map<string, Map<string, string>>;
  /** Some text was cut (attribute or span cap), left out, or is beyond the read bound. */
  truncated: boolean;
}

/**
 * The scored text of one trace, in arrival order (so a repeated key resolves the same way in
 * every run), up to {@link MAX_TRACE_TEXT_BYTES}. `bytes` is the size the trace holds (from
 * {@link scoredTextSizes}).
 */
export async function loadTraceText(
  tx: TenantTx,
  chain: LedgerContext,
  traceId: string,
  bytes: number,
): Promise<TraceText> {
  const rows = await tx.execute<{
    span_id: string;
    key: string;
    value: string | null;
    truncated: boolean;
  }>(sql`
    select span_id, key, value, truncated from (
      select id, span_id, key, value, truncated,
        sum(bytes) over (order by id) as running
      from span_text
      where tenant_id = ${chain.tenantId} and project_id = ${chain.projectId}
        and environment_id = ${chain.environmentId} and trace_id = ${traceId}
        and location = 'span'
        and (key ~ ${SCORED_TEXT_KEY} or key = ${OMITTED_TEXT_KEY})
        and (value is not null or truncated or key = ${OMITTED_TEXT_KEY})
    ) r
    where running <= ${MAX_TRACE_TEXT_BYTES}
    order by id`);
  const spans = new Map<string, Map<string, string>>();
  let truncated = bytes > MAX_TRACE_TEXT_BYTES;
  for (const row of rows) {
    if (row.truncated || row.key === OMITTED_TEXT_KEY) truncated = true;
    if (row.value === null) continue;
    const texts = spans.get(row.span_id) ?? new Map<string, string>();
    texts.set(row.key, row.value);
    spans.set(row.span_id, texts);
  }
  return { spans, truncated };
}

/** `ctxflow.usage` spans of the ledger, as the adapter names them (see `usage-core.ts`). */
const USAGE_SPAN = sql`${evidenceEvent.kind} = 'span' and ${evidenceEvent.payload} -> 'span' ->> 'name' = 'ctxflow.usage'`;
const PARENT = sql`${evidenceEvent.payload} -> 'span' ->> 'parentSpanId'`;
const FIRST_LINK = sql`${evidenceEvent.payload} -> 'span' -> 'links' -> 0 ->> 'traceId'`;

/**
 * The turn traces among `turnTraces` that a `ctxflow.usage` span speaks for, whatever it says (a
 * verdict, no items, no method, a reason the core does not know): read from the ledger, so it
 * does not depend on which rows the span gave. A span names the turn of its own trace when it has
 * a parent there (or no link), else the trace of its first span link. A dead-lettered span does
 * not count.
 *
 * Two sources, so that the rule matches the adapter's (a usage span is one named `ctxflow.usage`
 * or with a `ctxflow.usage.*` attribute): the ledger, for the spans named `ctxflow.usage`
 * (indexed), whatever they say; and the usage and not-evaluated rows read from a span, which any
 * usage span with a verdict leaves, whatever its name. `rebuilt`: source traces rebuilt in the
 * same batch; their rows are left out, the batch says what they now yield (see `usageSpanTurn`).
 * Only a span with another name and no verdict, in an earlier batch, is not seen.
 */
export async function loadTurnsWithVerdict(
  tx: TenantTx,
  chain: LedgerContext,
  turnTraces: readonly string[],
  rebuilt: readonly string[],
): Promise<Set<string>> {
  const found = new Set<string>();
  const notSkipped = sql`not exists (select 1 from normalize_skipped s
    where s.tenant_id = ${evidenceEvent.tenantId} and s.project_id = ${evidenceEvent.projectId}
      and s.environment_id = ${evidenceEvent.environmentId} and s.seq = ${evidenceEvent.seq})`;
  for (const part of slices(turnTraces)) {
    const own = await tx
      .selectDistinct({ traceId: evidenceEvent.traceId })
      .from(evidenceEvent)
      .where(
        and(
          ...inChain(evidenceEvent, chain),
          inArray(evidenceEvent.traceId, part),
          USAGE_SPAN,
          or(
            sql`${PARENT} <> ''`,
            sql`${FIRST_LINK} is null`,
            sql`${FIRST_LINK} = ${evidenceEvent.traceId}`,
          ),
          notSkipped,
        ),
      );
    for (const row of own) if (row.traceId !== null) found.add(row.traceId);
    const linked = await tx
      .selectDistinct({ turn: sql<string>`${FIRST_LINK}` })
      .from(evidenceEvent)
      .where(
        and(
          ...inChain(evidenceEvent, chain),
          // Written as the index predicate, so the partial index applies.
          sql`${evidenceEvent.kind} = 'span' and ${evidenceEvent.payload} -> 'span' ->> 'name' = 'ctxflow.usage'`,
          sql`${PARENT} = ''`,
          sql`${FIRST_LINK} in (${sql.join(
            part.map((t) => sql`${t}`),
            sql`, `,
          )})`,
          notSkipped,
        ),
      );
    for (const row of linked) found.add(row.turn);
    const notRebuilt = (column: Parameters<typeof notInArray>[0]) =>
      rebuilt.length === 0 ? undefined : notInArray(column, [...rebuilt]);
    const assessed = await tx
      .selectDistinct({ turnTraceId: usageAssessment.turnTraceId })
      .from(usageAssessment)
      .where(
        and(
          ...inChain(usageAssessment, chain),
          inArray(usageAssessment.turnTraceId, part),
          sql`${usageAssessment.sourceSpanRef} <> ${CORE_USAGE_SPAN_REF}`,
          notRebuilt(usageAssessment.sourceTraceId),
        ),
      );
    const unevaluated = await tx
      .selectDistinct({ turnTraceId: usageUnevaluated.turnTraceId })
      .from(usageUnevaluated)
      .where(
        and(
          ...inChain(usageUnevaluated, chain),
          inArray(usageUnevaluated.turnTraceId, part),
          notRebuilt(usageUnevaluated.sourceTraceId),
        ),
      );
    for (const row of [...assessed, ...unevaluated]) found.add(row.turnTraceId);
  }
  return found;
}
