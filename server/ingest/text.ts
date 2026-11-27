/**
 * Text of a span as it is stored apart from the ledger (ADR-014): the content attributes that
 * `splitContent` took off the span, its events and links, and the status message, each as one
 * text with its size, under the caps below. Pure functions, no state.
 */
import { anyValueToJson } from "./attributes";
import type { AnyValue, KeyValue } from "./otlp-schema";
import { isInputOutputKey, isItemTextKey } from "../text/roles";

/** Most UTF-8 bytes kept of one attribute value; the rest is cut (`truncated`). */
const MAX_TEXT_BYTES_PER_ATTRIBUTE = 64 * 1024;
/**
 * Most UTF-8 bytes kept per span (all its texts). Past it, a text is not kept: its row says so
 * (`truncated`, no value). The request itself is at most 5 MiB.
 */
const MAX_TEXT_BYTES_PER_SPAN = 512 * 1024;

/**
 * Most text rows per span: past it, the remaining texts become one row with
 * {@link OMITTED_TEXT_KEY} (their total size, no value).
 */
const MAX_TEXT_ROWS_PER_SPAN = 256;
/**
 * Most text rows per request (all spans, markers apart): past it, every further span with text
 * gets only the {@link OMITTED_TEXT_KEY} row.
 */
export const MAX_TEXT_ROWS_PER_REQUEST = 10_000;

/** Key of the row that stands for the texts of a span left out by the row caps. */
export const OMITTED_TEXT_KEY = "ctxflow.text.omitted";

/** Where a text sat in the span. */
type TextLocation = "span" | "event" | "link" | "status";

/** Key of the status message in the text store. */
export const STATUS_MESSAGE_KEY = "status.message";

/** One text, ready to be stored. `value` is null when the span cap left no room for it. */
export interface TextDraft {
  location: TextLocation;
  /** Index of the event or link; 0 for the span and the status. */
  position: number;
  key: string;
  value: string | null;
  /** Size of the whole value as received, in UTF-8 bytes. */
  bytes: number;
  truncated: boolean;
  /** On the {@link OMITTED_TEXT_KEY} row: the omitted keys a turn would show. */
  omittedKeys?: string[];
}

/** The texts of one span of a batch (`span` is its index in `LedgerBatch.spans`). */
export interface SpanTexts {
  span: number;
  traceId: string;
  spanId: string;
  /** Start of the span; null when it did not say. */
  startedAt: Date | null;
  texts: TextDraft[];
}

/** A string value as is; any other value as JSON (bytes as base64). */
function asText(value: AnyValue | undefined): string {
  if (value?.stringValue !== undefined) return value.stringValue;
  return JSON.stringify(anyValueToJson(value));
}

/** The first `max` UTF-8 bytes of `text`, cut at a code point boundary. */
function cutUtf8(text: string, max: number): string {
  const bytes = Buffer.from(text, "utf8");
  if (bytes.length <= max) return text;
  let end = max;
  // Back off continuation bytes (10xxxxxx) so the cut never splits a code point.
  while (end > 0 && ((bytes[end] ?? 0) & 0xc0) === 0x80) end -= 1;
  return bytes.subarray(0, end).toString("utf8");
}

/** Raw texts of a span before the caps: one per content attribute, plus the status message. */
export interface RawText {
  location: TextLocation;
  position: number;
  attribute: KeyValue;
}

/**
 * Applies the caps to the texts of one span, in order: each value is cut to
 * {@link MAX_TEXT_BYTES_PER_ATTRIBUTE}; once {@link MAX_TEXT_BYTES_PER_SPAN} is spent, later
 * values are not kept (their row keeps the key and size). At most {@link MAX_TEXT_ROWS_PER_SPAN}
 * rows, and no more than `budget.rows` (what is left of the request's rows): the rest is folded
 * into one {@link OMITTED_TEXT_KEY} row with their total size and the keys among them that a turn
 * shows. The texts a turn shows (status message, inputs, outputs, item texts) are kept first.
 */
export function draftTexts(
  raw: readonly RawText[],
  budget: { rows: number },
): TextDraft[] {
  const limit = Math.max(0, Math.min(MAX_TEXT_ROWS_PER_SPAN, budget.rows));
  // What the turn shows first comes first: inputs, outputs and the status message, then item
  // texts, then the rest.
  const priority = (r: RawText): number => {
    if (r.location === "status") return 0;
    if (r.location !== "span") return 2;
    if (isInputOutputKey(r.attribute.key)) return 0;
    return isItemTextKey(r.attribute.key) ? 1 : 2;
  };
  const shown = (r: RawText): boolean => priority(r) < 2;
  const ordered = [0, 1, 2].flatMap((p) =>
    raw.filter((r) => priority(r) === p),
  );
  const keep = raw.length <= limit ? raw.length : Math.max(0, limit - 1);
  budget.rows -= keep;
  let room = MAX_TEXT_BYTES_PER_SPAN;
  const drafts: TextDraft[] = ordered
    .slice(0, keep)
    .map(({ location, position, attribute }) => {
      const full = asText(attribute.value);
      const bytes = Buffer.byteLength(full, "utf8");
      const cap = Math.min(MAX_TEXT_BYTES_PER_ATTRIBUTE, room);
      let value: string | null = null;
      if (bytes === 0) value = "";
      else if (cap > 0) value = cutUtf8(full, cap);
      const kept = value === null ? 0 : Buffer.byteLength(value, "utf8");
      room -= kept;
      return {
        location,
        position,
        key: attribute.key,
        value,
        bytes,
        truncated: kept < bytes,
      };
    });
  if (keep < raw.length) {
    drafts.push({
      location: "span",
      position: 0,
      key: OMITTED_TEXT_KEY,
      value: null,
      omittedKeys: ordered
        .slice(keep)
        .filter(shown)
        .map((r) => r.attribute.key),
      bytes: ordered
        .slice(keep)
        .reduce(
          (n, r) => n + Buffer.byteLength(asText(r.attribute.value), "utf8"),
          0,
        ),
      truncated: true,
    });
  }
  return drafts;
}
