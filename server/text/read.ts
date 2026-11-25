/**
 * The text of a turn (ADR-014): which stored text is the prompt, the answer, the input, result
 * and error of each tool call and the text of each retrieved item, each with a state. Two round
 * trips: the turn, its calls and items, the settings and the text rows without their values;
 * then only the values that are shown. Bounded: at most {@link MAX_TEXT_CALLS} tool calls,
 * {@link MAX_TEXT_ROWS} rows read and {@link MAX_RESPONSE_TEXT_BYTES} of text (the rest is
 * `not_shown`).
 */
import { and, asc, eq, inArray, sql } from "drizzle-orm";
import { MAX_ITEMS_PER_CALL } from "#shared/agent-read";
import type {
  ItemText,
  TextValue,
  ToolCallText,
  TurnText,
} from "#shared/turn-text";
import { contextItem, project, spanText, toolCall, turn } from "../db/schema";
import { inChain } from "../analytics/slice";
import { OMITTED_TEXT_KEY, STATUS_MESSAGE_KEY } from "../ingest/text";
import type { LedgerContext } from "../ledger";
import type { TenantTx } from "../utils/tenant";
import { INPUT_KEYS, OUTPUT_KEYS, itemContentKeys } from "./roles";

/** Tool calls a response covers (in time order); later ones are left out (`toolCallsTruncated`). */
const MAX_TEXT_CALLS = 100;
/** Text rows (without values) read for one turn. */
const MAX_TEXT_ROWS = 5000;
/** Text a response holds, in UTF-8 bytes; values past it are `not_shown`. */
const MAX_RESPONSE_TEXT_BYTES = 2 * 1024 * 1024;
/** Largest value one row holds (the per-attribute cap of ingestion). */
const MAX_VALUE_BYTES = 64 * 1024;

/** A text row without its value. */
interface TextRow {
  id: number;
  seq: number;
  spanId: string;
  startedAt: Date | null;
  key: string;
  live: boolean;
  bytes: number;
  truncated: boolean;
  receivedAt: Date;
  expiredAt: Date | null;
}

const NOT_RECEIVED: TextValue = {
  state: "not_received",
  text: null,
  key: null,
  bytes: null,
  receivedAt: null,
};

/**
 * Keys whose text a turn shows: the role keys, the item texts and the status message, and the row
 * that stands for texts left out by the row caps.
 */
const SHOWN = sql`(${spanText.location} = 'status' or (${spanText.location} = 'span' and (
  ${spanText.key} in (${sql.join(
    [...INPUT_KEYS, ...OUTPUT_KEYS, OMITTED_TEXT_KEY].map((k) => sql`${k}`),
    sql`, `,
  )})
  or ${spanText.key} like 'retrieval.documents.%.document.content'
  or ${spanText.key} like 'reranker.output_documents.%.document.content')))`;

/** Ids of the rows whose values fit in the response, in order (each value counted once). */
function withinBudget(rows: readonly TextRow[]): number[] {
  const ids: number[] = [];
  let budget = MAX_RESPONSE_TEXT_BYTES;
  for (const r of rows) {
    if (ids.includes(r.id)) continue;
    const size = Math.min(r.bytes, MAX_VALUE_BYTES);
    if (size > budget) continue;
    budget -= size;
    ids.push(r.id);
  }
  return ids;
}

/** The text of turn `turnId` of `chain`, or null when the chain has no such turn. */
export async function turnText(
  tx: TenantTx,
  chain: LedgerContext,
  turnId: number,
): Promise<TurnText | null> {
  const turnQuery = tx
    .select({
      traceId: turn.traceId,
      rootSpanId: turn.rootSpanId,
      evidenceIds: turn.evidenceIds,
    })
    .from(turn)
    .where(and(...inChain(turn, chain), eq(turn.id, turnId)));
  const callsQuery = tx
    .select({ id: toolCall.id, spanRef: toolCall.spanRef })
    .from(toolCall)
    .where(and(...inChain(toolCall, chain), eq(toolCall.turnId, turnId)))
    // The order of the turn detail: start of the span, then arrival, then id.
    .orderBy(
      sql`${toolCall.startedAt} asc nulls last`,
      sql`${toolCall.evidenceIds}[1] asc`,
      asc(toolCall.id),
    )
    .limit(MAX_TEXT_CALLS + 1);
  const itemsQuery = tx
    .select({
      toolCallId: contextItem.toolCallId,
      rank: contextItem.rank,
      evidenceIds: contextItem.evidenceIds,
    })
    .from(contextItem)
    .innerJoin(toolCall, eq(toolCall.id, contextItem.toolCallId))
    .where(and(...inChain(toolCall, chain), eq(toolCall.turnId, turnId)))
    .orderBy(asc(contextItem.toolCallId), asc(contextItem.rank));
  const settingsQuery = tx
    .select({
      storeText: project.storeText,
      retentionDays: project.textRetentionDays,
    })
    .from(project)
    .where(
      and(
        eq(project.tenantId, chain.tenantId),
        eq(project.id, chain.projectId),
      ),
    );
  // Every text row of the turn's trace that a turn shows, oldest span first.
  const rowsQuery = tx
    .select({
      id: spanText.id,
      seq: spanText.seq,
      spanId: spanText.spanId,
      startedAt: spanText.startedAt,
      key: spanText.key,
      live: sql<boolean>`${spanText.value} is not null`,
      bytes: spanText.bytes,
      truncated: spanText.truncated,
      receivedAt: spanText.receivedAt,
      expiredAt: spanText.expiredAt,
    })
    .from(spanText)
    .where(
      and(
        ...inChain(spanText, chain),
        sql`${spanText.traceId} = (select ${turn.traceId} from ${turn} where ${turn.id} = ${turnId})`,
        SHOWN,
      ),
    )
    .orderBy(asc(spanText.seq), asc(spanText.id))
    .limit(MAX_TEXT_ROWS);
  const [[found], allCalls, items, [settings], rows] = await Promise.all([
    turnQuery,
    callsQuery,
    itemsQuery,
    settingsQuery,
    rowsQuery,
  ]);
  if (found === undefined || settings === undefined) return null;
  const calls = allCalls.slice(0, MAX_TEXT_CALLS);

  // A span sent twice is stored twice: its latest copy wins. `spanOfSeq` maps every ledger seq
  // that brought text to its span.
  const bySpan = new Map<string, Map<string, TextRow>>();
  const spanOfSeq = new Map<number, string>();
  for (const row of rows) {
    const keys = bySpan.get(row.spanId) ?? new Map<string, TextRow>();
    keys.set(row.key, row);
    bySpan.set(row.spanId, keys);
    spanOfSeq.set(row.seq, row.spanId);
  }
  /** The first of `keys` the span has; else its row of texts left out by the caps, if any. */
  const pick = (spanId: string, keys: readonly string[]): TextRow | null => {
    const texts = bySpan.get(spanId);
    for (const key of keys) {
      const row = texts?.get(key);
      if (row !== undefined) return row;
    }
    return texts?.get(OMITTED_TEXT_KEY) ?? null;
  };
  // Prompt and answer: the root span's, else the first input and the last output of the turn's
  // own other spans (the LLM calls its evidence names), in execution order.
  const callSpans = new Set(allCalls.map((c) => c.spanRef));
  const own = new Set(found.evidenceIds);
  const others = rows
    .filter(
      (r) =>
        own.has(r.seq) &&
        r.spanId !== found.rootSpanId &&
        !callSpans.has(r.spanId),
    )
    .sort(
      (a, b) =>
        (a.startedAt?.getTime() ?? Number.MAX_SAFE_INTEGER) -
          (b.startedAt?.getTime() ?? Number.MAX_SAFE_INTEGER) || a.seq - b.seq,
    )
    .map((r) => r.spanId)
    .filter((id, i, all) => all.indexOf(id) === i)
    .map((id) => ({ id }));
  const prompt =
    pick(found.rootSpanId, INPUT_KEYS) ??
    others.map((o) => pick(o.id, INPUT_KEYS)).find((r) => r !== null) ??
    null;
  const answer =
    pick(found.rootSpanId, OUTPUT_KEYS) ??
    [...others]
      .reverse()
      .map((o) => pick(o.id, OUTPUT_KEYS))
      .find((r) => r !== null) ??
    null;
  // The text of an item sits on the span that returned it (a retriever, maybe a child of the
  // call's span): one of the spans its evidence names.
  const perCall = new Map<number, { rank: number; row: TextRow | null }[]>();
  for (const item of items) {
    const list = perCall.get(item.toolCallId) ?? [];
    if (list.length >= MAX_ITEMS_PER_CALL) continue;
    const keys = itemContentKeys(item.rank);
    const row =
      item.evidenceIds
        .map((seq) => spanOfSeq.get(seq))
        .map((spanId) => (spanId === undefined ? null : pick(spanId, keys)))
        .find((r) => r !== null) ?? null;
    list.push({ rank: item.rank, row });
    perCall.set(item.toolCallId, list);
  }
  const callRows = calls.map((c) => ({
    id: c.id,
    input: pick(c.spanRef, INPUT_KEYS),
    output: pick(c.spanRef, OUTPUT_KEYS),
    error: pick(c.spanRef, [STATUS_MESSAGE_KEY]),
    items: perCall.get(c.id) ?? [],
  }));

  // Stage 2: the values of the texts that are shown and still held, in the order of the response,
  // while they fit in the response.
  const candidates = [
    prompt,
    answer,
    ...callRows.flatMap((c) => [
      c.input,
      c.output,
      c.error,
      ...c.items.map((i) => i.row),
    ]),
  ].filter((r): r is TextRow => r !== null && r.live);
  const ids = withinBudget(candidates);
  const fetched = new Set(ids);
  const values = new Map<number, string>();
  if (ids.length > 0) {
    const held = await tx
      .select({ id: spanText.id, value: spanText.value })
      .from(spanText)
      .where(and(...inChain(spanText, chain), inArray(spanText.id, ids)));
    for (const { id, value } of held) {
      if (value !== null) values.set(id, value);
    }
  }
  const view = (row: TextRow | null): TextValue => {
    if (row === null) return NOT_RECEIVED;
    const text = values.get(row.id) ?? null;
    const base = {
      key: row.key,
      bytes: row.bytes,
      receivedAt: row.receivedAt.toISOString(),
    };
    if (text !== null) {
      return {
        ...base,
        state: row.truncated ? "truncated" : "stored",
        text,
      };
    }
    if (row.live && !fetched.has(row.id)) {
      return { ...base, state: "not_shown", text: null };
    }
    // Expired between the two reads, or earlier: either way the text is gone.
    return {
      ...base,
      state: row.expiredAt !== null || row.live ? "expired" : "over_cap",
      text: null,
    };
  };
  const toolCalls: ToolCallText[] = callRows.map((c) => ({
    toolCallId: c.id,
    input: view(c.input),
    output: view(c.output),
    error: view(c.error),
    items: c.items.map((i): ItemText => ({
      rank: i.rank,
      content: view(i.row),
    })),
  }));
  return {
    storeText: settings.storeText,
    retentionDays: settings.retentionDays,
    prompt: view(prompt),
    answer: view(answer),
    toolCalls,
    toolCallsTruncated: allCalls.length > MAX_TEXT_CALLS,
  };
}
