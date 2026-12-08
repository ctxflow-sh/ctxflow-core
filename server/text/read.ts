/**
 * The text of a turn (ADR-014): which stored text is the prompt, the answer, the input, result
 * and error of each tool call and the text of each retrieved item, each with a state.
 *
 * Only the rows a turn shows are read, by span and key, never a slice of the whole trace: the
 * root span's inputs and outputs, those of the calls shown, the item texts of their items, and,
 * when the root has no prompt or answer, the first input and the last output of the turn's own
 * spans (the descendants of the root outside the tool calls, by start time). Bounded: at most
 * {@link MAX_TEXT_CALLS} tool calls, {@link MAX_ITEM_ROWS} item rows and
 * {@link MAX_RESPONSE_TEXT_BYTES} of text; a stored text left out by a bound is `not_shown`,
 * never `not_received`.
 */
import { and, asc, eq, inArray, sql, type SQL } from "drizzle-orm";
import { MAX_ITEMS_PER_CALL } from "#shared/agent-read";
import type {
  ItemText,
  TextValue,
  ToolCallText,
  TurnText,
} from "#shared/turn-text";
import { project, spanText } from "../db/schema";
import { inChain } from "../analytics/slice";
import {
  callsOfTurn,
  loadItems,
  type DetailTrace,
  type TurnView,
} from "../analytics/turns";
import { OMITTED_TEXT_KEY, STATUS_MESSAGE_KEY } from "../ingest/text";
import type { LedgerContext } from "../ledger";
import type { TenantTx } from "../utils/tenant";
import { INPUT_KEYS, OUTPUT_KEYS, itemContentKeys } from "./roles";

/** Tool calls a response covers (in time order); later ones are left out (`toolCallsTruncated`). */
const MAX_TEXT_CALLS = 100;
/** Item text rows read for one turn; items whose row is past it are `not_shown`. */
const MAX_ITEM_ROWS = MAX_TEXT_CALLS * MAX_ITEMS_PER_CALL;
/** Rows read to find the first input and the last output of the turn's own spans. */
const FALLBACK_ROWS = 50;
/** Text a response holds, in UTF-8 bytes; values past it are `not_shown`. */
const MAX_RESPONSE_TEXT_BYTES = 2 * 1024 * 1024;
/** Largest value one row holds (the per-attribute cap of ingestion). */
const MAX_VALUE_BYTES = 64 * 1024;

/** A text row without its value. */
interface TextRow {
  id: number;
  seq: number;
  spanId: string;
  key: string;
  live: boolean;
  bytes: number;
  truncated: boolean;
  receivedAt: Date;
  expiredAt: Date | null;
  omittedKeys: string[] | null;
}

/** A text to show: a row, nothing (`null`), or a row that a bound left unread (`unread`). */
type Found = TextRow | null | "unread";

const NOT_RECEIVED: TextValue = {
  state: "not_received",
  text: null,
  key: null,
  bytes: null,
  receivedAt: null,
};

const ROW = {
  id: spanText.id,
  seq: spanText.seq,
  spanId: spanText.spanId,
  key: spanText.key,
  live: sql<boolean>`${spanText.value} is not null`,
  bytes: spanText.bytes,
  truncated: spanText.truncated,
  receivedAt: spanText.receivedAt,
  expiredAt: spanText.expiredAt,
  omittedKeys: spanText.omittedKeys,
};

/** Rows of one key set: the span's own text rows (`span` and `status`) and its omitted marker. */
function keyIn(keys: readonly string[]): SQL {
  return and(
    inArray(spanText.location, ["span", "status"]),
    inArray(spanText.key, [...keys, OMITTED_TEXT_KEY]),
  ) as SQL;
}

const CALL_KEYS = [...INPUT_KEYS, ...OUTPUT_KEYS, STATUS_MESSAGE_KEY];

/** Rows by span, then key; a span sent twice is stored twice and its latest copy wins. */
function bySpanKey(
  rows: readonly TextRow[],
): Map<string, Map<string, TextRow>> {
  const out = new Map<string, Map<string, TextRow>>();
  for (const row of [...rows].sort((a, b) => a.seq - b.seq)) {
    const keys = out.get(row.spanId) ?? new Map<string, TextRow>();
    keys.set(row.key, row);
    out.set(row.spanId, keys);
  }
  return out;
}

/**
 * The first of `keys` the texts have; else the span's omitted marker when one of `keys` is among
 * the texts it stands for; else null.
 */
function pick(
  texts: Map<string, TextRow> | undefined,
  keys: readonly string[],
): TextRow | null {
  for (const key of keys) {
    const row = texts?.get(key);
    if (row !== undefined) return row;
  }
  const marker = texts?.get(OMITTED_TEXT_KEY);
  return marker?.omittedKeys?.some((k) => keys.includes(k)) === true
    ? marker
    : null;
}

/**
 * The LLM calls of the turn: descendants of `root` (not itself) that are LLM spans, outside every
 * tool call of the turn and its subtree.
 */
function ownLlmSpans(
  trace: DetailTrace,
  root: string,
  calls: ReadonlySet<string>,
): string[] {
  const children = new Map<string, string[]>();
  for (const s of trace.spans) {
    if (s.parentSpanId === null) continue;
    children.set(s.parentSpanId, [...(children.get(s.parentSpanId) ?? []), s.spanId]);
  }
  const out: string[] = [];
  const seen = new Set<string>([root]);
  const queue = [...(children.get(root) ?? [])];
  for (let id = queue.shift(); id !== undefined; id = queue.shift()) {
    if (calls.has(id) || seen.has(id)) continue;
    seen.add(id);
    if (trace.byId.get(id)?.llmOperation != null) out.push(id);
    queue.push(...(children.get(id) ?? []));
  }
  return out;
}

/** Ids of the rows whose values fit in the response, in order (each value counted once). */
function withinBudget(rows: readonly TextRow[]): Set<number> {
  const ids = new Set<number>();
  let budget = MAX_RESPONSE_TEXT_BYTES;
  for (const r of rows) {
    if (ids.has(r.id)) continue;
    const size = Math.min(r.bytes, MAX_VALUE_BYTES);
    if (size > budget) continue;
    budget -= size;
    ids.add(r.id);
  }
  return ids;
}

/**
 * The first input (or the last output) among `spans`, by span start time, then arrival; null when
 * none has one. One query, only when the root span lacks it.
 */
async function fallbackRole(
  tx: TenantTx,
  inTrace: SQL | undefined,
  spans: readonly string[],
  role: "input" | "output",
): Promise<TextRow | null> {
  if (spans.length === 0) return null;
  const keys = role === "input" ? INPUT_KEYS : OUTPUT_KEYS;
  const first = role === "input";
  const rows = await tx
    .select(ROW)
    .from(spanText)
    .where(
      and(
        inTrace,
        inArray(spanText.spanId, [...spans]),
        eq(spanText.location, "span"),
        inArray(spanText.key, [...keys]),
      ),
    )
    .orderBy(
      first
        ? sql`${spanText.startedAt} asc nulls last`
        : sql`${spanText.startedAt} desc nulls last`,
      first ? asc(spanText.seq) : sql`${spanText.seq} desc`,
    )
    .limit(FALLBACK_ROWS);
  const span = rows[0]?.spanId;
  if (span === undefined) return null;
  return pick(bySpanKey(rows.filter((r) => r.spanId === span)).get(span), keys);
}

/**
 * Exactly the (span seq, key) pairs of the items shown, as two parallel arrays: the item row
 * budget counts nothing else. An item's text sits on the span version of the call that returned it.
 */
function itemKeyPairs(
  items: readonly { rank: number; seq: number }[],
): { pairSeqs: number[]; pairKeys: string[] } {
  const pairs = new Map<string, { seq: number; key: string }>();
  for (const i of items) {
    for (const key of itemContentKeys(i.rank)) {
      pairs.set(`${i.seq}|${key}`, { seq: i.seq, key });
    }
  }
  const all = [...pairs.values()];
  return { pairSeqs: all.map((p) => p.seq), pairKeys: all.map((p) => p.key) };
}

/** Rows by ledger seq, then key: an item's evidence names the span that returned it. */
function bySeqKey(rows: readonly TextRow[]): Map<number, Map<string, TextRow>> {
  const out = new Map<number, Map<string, TextRow>>();
  for (const row of rows) {
    const keys = out.get(row.seq) ?? new Map<string, TextRow>();
    keys.set(row.key, row);
    out.set(row.seq, keys);
  }
  return out;
}

/** The text of the turn `turn` of `chain`, or null when the project is gone. */
export async function turnText(
  tx: TenantTx,
  chain: LedgerContext,
  turn: TurnView,
): Promise<TurnText | null> {
  const found = { traceId: turn.key.traceId, rootSpanId: turn.key.spanId };
  const everyCall = callsOfTurn(turn.trace, turn.key.spanId);
  const calls = everyCall.slice(0, MAX_TEXT_CALLS);
  const [itemsByCall, [settings]] = await Promise.all([
    loadItems(tx, calls, MAX_ITEMS_PER_CALL),
    tx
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
      ),
  ]);
  if (settings === undefined) return null;
  // Every tool call of the turn, shown or not: their spans are never the prompt or the answer.
  const callSpans = new Set(everyCall.map((c) => c.spanId));
  const shownItems = calls.flatMap((c) =>
    (itemsByCall.get(c.spanId) ?? []).map((i) => ({
      toolCallId: c.spanId,
      rank: i.rank,
      seq: c.seq,
    })),
  );
  const itemSeqs = [...new Set(shownItems.map((i) => i.seq))];
  const { pairSeqs, pairKeys } = itemKeyPairs(shownItems);

  // Stage 2: the rows the turn shows, by span and key, and the spans of the trace.
  const inTrace = and(
    ...inChain(spanText, chain),
    eq(spanText.traceId, found.traceId),
  );
  const [rootRows, callRows, itemRows, itemMarkers] =
    await Promise.all([
      tx
        .select(ROW)
        .from(spanText)
        .where(
          and(
            inTrace,
            eq(spanText.spanId, found.rootSpanId),
            keyIn([...INPUT_KEYS, ...OUTPUT_KEYS]),
          ),
        ),
      calls.length === 0
        ? []
        : tx
            .select(ROW)
            .from(spanText)
            .where(
              and(
                inTrace,
                inArray(
                  spanText.spanId,
                  calls.map((c) => c.spanId),
                ),
                keyIn(CALL_KEYS),
              ),
            ),
      itemSeqs.length === 0
        ? []
        : tx
            .select(ROW)
            .from(spanText)
            .where(
              and(
                inTrace,
                eq(spanText.location, "span"),
                sql`(${spanText.seq}, ${spanText.key}) in (select * from unnest(
                ${sql.param(pairSeqs)}::bigint[], ${sql.param(pairKeys)}::text[]))`,
              ),
            )
            .orderBy(asc(spanText.seq), asc(spanText.id))
            .limit(MAX_ITEM_ROWS + 1),
      // The omitted-texts marker of each span that returned items (one per span at most).
      itemSeqs.length === 0
        ? []
        : tx
            .select(ROW)
            .from(spanText)
            .where(
              and(
                inTrace,
                inArray(spanText.seq, itemSeqs),
                eq(spanText.key, OMITTED_TEXT_KEY),
              ),
            ),
    ]);
  const root = bySpanKey(rootRows).get(found.rootSpanId);
  const callTexts = bySpanKey(callRows);
  const itemsCut = itemRows.length > MAX_ITEM_ROWS;
  // Item rows by ledger seq: the item's own evidence names the span that returned it.
  const itemBySeq = bySeqKey([
    ...itemRows.slice(0, MAX_ITEM_ROWS),
    ...itemMarkers,
  ]);

  // Stage 3, only when the root lacks them: from the turn's own spans.
  const own = ownLlmSpans(turn.trace, found.rootSpanId, callSpans);
  const prompt =
    pick(root, INPUT_KEYS) ?? (await fallbackRole(tx, inTrace, own, "input"));
  const answer =
    pick(root, OUTPUT_KEYS) ?? (await fallbackRole(tx, inTrace, own, "output"));

  const itemFound = (item: (typeof shownItems)[number]): Found => {
    const keys = itemContentKeys(item.rank);
    const row = pick(itemBySeq.get(item.seq), keys);
    if (row !== null) return row;
    return itemsCut ? "unread" : null;
  };
  const perCall = new Map<string, { rank: number; row: Found }[]>();
  for (const item of shownItems) {
    const list = perCall.get(item.toolCallId) ?? [];
    list.push({ rank: item.rank, row: itemFound(item) });
    perCall.set(item.toolCallId, list);
  }
  const shownCallsRows = calls.map((c) => {
    const texts = callTexts.get(c.spanId);
    return {
      id: c.spanId,
      input: pick(texts, INPUT_KEYS),
      output: pick(texts, OUTPUT_KEYS),
      error: pick(texts, [STATUS_MESSAGE_KEY]),
      items: perCall.get(c.spanId) ?? [],
    };
  });

  // Stage 4: the values shown and still held, in the order of the response, while they fit.
  const candidates = [
    prompt,
    answer,
    ...shownCallsRows.flatMap((c) => [
      c.input,
      c.output,
      c.error,
      ...c.items.map((i) => i.row),
    ]),
  ].filter((r): r is TextRow => r !== null && r !== "unread" && r.live);
  const fetched = withinBudget(candidates);
  const values = new Map<number, string>();
  if (fetched.size > 0) {
    const held = await tx
      .select({ id: spanText.id, value: spanText.value })
      .from(spanText)
      .where(
        and(...inChain(spanText, chain), inArray(spanText.id, [...fetched])),
      );
    for (const { id, value } of held) {
      if (value !== null) values.set(id, value);
    }
  }
  const view = (row: Found): TextValue => {
    if (row === null) return NOT_RECEIVED;
    if (row === "unread") return { ...NOT_RECEIVED, state: "not_shown" };
    const base = {
      key: row.key,
      bytes: row.bytes,
      receivedAt: row.receivedAt.toISOString(),
    };
    const text = values.get(row.id) ?? null;
    if (text !== null) {
      return { ...base, state: row.truncated ? "truncated" : "stored", text };
    }
    if (row.live && !fetched.has(row.id)) {
      return { ...base, state: "not_shown", text: null };
    }
    // Expired between the reads, or earlier: either way the text is gone. A marker (no value,
    // not expired) stands for texts left out by the caps.
    return {
      ...base,
      state: row.expiredAt !== null || row.live ? "expired" : "over_cap",
      text: null,
    };
  };
  const toolCalls: ToolCallText[] = shownCallsRows.map((c) => ({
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
    toolCallsTruncated: everyCall.length > MAX_TEXT_CALLS,
  };
}
