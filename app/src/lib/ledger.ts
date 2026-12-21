/** Pure helpers of the ledger viewer: kinds, hashes, table rows with their gaps and the JSON highlight. */
import type { LedgerEventSummaryBody } from "@/generated/api/types.gen";

export type LedgerKind = LedgerEventSummaryBody["kind"];

/** A full hash as the API takes it: 64 lowercase hex characters. */
const FULL_HASH = /^[0-9a-f]{64}$/;

/** The hash typed in the search: trimmed and lower-cased; null when it is not 64 hex characters. */
export function normalizeHash(raw: string): string | null {
  const hash = raw.trim().toLowerCase();
  return FULL_HASH.test(hash) ? hash : null;
}

/** Title of an event of this kind: "Span event". */
export const KIND_TITLE: Record<LedgerKind, string> = {
  span: "Span event",
  resource: "Resource event",
  scope: "Scope event",
};

/** The `seq` of a URL param: a positive integer, else null. */
export function parseSeq(raw: string | undefined): number | null {
  if (raw === undefined || !/^[1-9]\d{0,14}$/.test(raw)) return null;
  return Number(raw);
}

/** What a row of the table is: an event, or the run of events a hidden trace keeps out of the page. */
export type LedgerTableRow =
  | { type: "event"; event: LedgerEventSummaryBody }
  | { type: "gap"; from: number; to: number };

/**
 * The events of a page (newest first) with a gap row where their `seq` jumps: those events are
 * hidden. `above` and `below` are the exclusive `seq` bounds of the page: the nearest event outside
 * it on each side that is known (null: unknown, no gap row at that edge).
 */
export function withGaps(
  events: LedgerEventSummaryBody[],
  bounds: { above: number | null; below: number | null } = {
    above: null,
    below: null,
  },
): LedgerTableRow[] {
  const rows: LedgerTableRow[] = [];
  const first = events[0];
  if (
    first !== undefined &&
    bounds.above !== null &&
    bounds.above - first.seq > 1
  )
    rows.push({ type: "gap", from: first.seq + 1, to: bounds.above - 1 });
  events.forEach((event, i) => {
    const newer = events[i - 1];
    if (newer !== undefined && newer.seq - event.seq > 1) {
      rows.push({ type: "gap", from: event.seq + 1, to: newer.seq - 1 });
    }
    rows.push({ type: "event", event });
  });
  const last = events.at(-1);
  if (
    last !== undefined &&
    bounds.below !== null &&
    last.seq - bounds.below > 1
  )
    rows.push({ type: "gap", from: bounds.below + 1, to: last.seq - 1 });
  return rows;
}

/** One piece of pretty-printed JSON and what it is, for the colour. */
export interface JsonToken {
  text: string;
  kind: "key" | "string" | "number" | "literal" | "punct" | "space";
}

const LITERALS = ["true", "false", "null"];
const PUNCT = "{}[],:";

/** The end (exclusive) of the string that starts at `start` (a `"`), skipping escaped characters. */
function stringEnd(text: string, start: number): number {
  let i = start + 1;
  while (i < text.length && text[i] !== '"') i += text[i] === "\\" ? 2 : 1;
  return Math.min(i + 1, text.length);
}

/** The end (exclusive) of the run that starts at `start` and keeps matching `inRun`. */
function runEnd(
  text: string,
  start: number,
  inRun: (char: string) => boolean,
): number {
  let i = start;
  while (i < text.length && inRun(text.charAt(i))) i += 1;
  return i;
}

/** The pretty-printed JSON of `value` split in coloured pieces (a scan of the text `JSON.stringify` wrote). */
export function highlightJson(value: unknown): JsonToken[] {
  const text = JSON.stringify(value, null, 2);
  const tokens: JsonToken[] = [];
  let i = 0;
  while (i < text.length) {
    const char = text.charAt(i);
    if (char === '"') {
      const end = stringEnd(text, i);
      const key = text.slice(end).trimStart().startsWith(":");
      tokens.push({ text: text.slice(i, end), kind: key ? "key" : "string" });
      i = end;
    } else if (PUNCT.includes(char)) {
      tokens.push({ text: char, kind: "punct" });
      i += 1;
    } else if (/\s/.test(char)) {
      const end = runEnd(text, i, (c) => /\s/.test(c));
      tokens.push({ text: text.slice(i, end), kind: "space" });
      i = end;
    } else {
      const end = runEnd(text, i, (c) => !PUNCT.includes(c) && !/\s/.test(c));
      const word = text.slice(i, end);
      tokens.push({
        text: word,
        kind: LITERALS.includes(word) ? "literal" : "number",
      });
      i = end;
    }
  }
  return tokens;
}
