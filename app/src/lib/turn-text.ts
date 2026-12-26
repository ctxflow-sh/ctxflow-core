/** The texts of a turn matched to the rows the turn view shows. */
import { DEFAULT_TEXT_RETENTION_DAYS } from "#shared/tenancy";
import { formatBytes, plural, utf8Bytes } from "@/lib/format";
import type { CallRow } from "@/lib/turn-view";
import type {
  AnalyticsTextValue as TextValue,
  AnalyticsToolCallText as ToolCallText,
  AnalyticsTurnText as TurnText,
} from "@/generated/api/types.gen";

/** "Store text" and retention, for the line that says why a text is missing. */
interface TextSettings {
  storeText: boolean;
  retentionDays: number;
}

/** Texts as a view gets them: `values` undefined while loading, null when they failed to load. */
export interface TextsOf<T> {
  values: T | null | undefined;
  settings: TextSettings;
}

/** The texts of one call row. */
export interface CallTexts {
  input: TextValue;
  output: TextValue;
  error: TextValue;
  /** Text of each retrieved item, by rank. */
  items: Map<number, TextValue>;
}

/** Settings before the texts arrive (the defaults of a project). */
export const DEFAULT_TEXT_SETTINGS: TextSettings = {
  storeText: true,
  retentionDays: DEFAULT_TEXT_RETENTION_DAYS,
};

/** The first value that arrived, else the first one (a pair of spans may carry it on either side). */
function firstHeld(values: TextValue[]): TextValue | undefined {
  return values.find((v) => v.state !== "not_received") ?? values[0];
}

/** A text that did not arrive. */
export const NOT_RECEIVED: TextValue = {
  state: "not_received",
  text: null,
  key: null,
  bytes: null,
  receivedAt: null,
};

/** A text left out of the response. */
const NOT_SHOWN: TextValue = { ...NOT_RECEIVED, state: "not_shown" };

/** Texts of each call row, by row id. */
export function callTexts(
  text: TurnText,
  rows: readonly CallRow[],
): Map<string, CallTexts> {
  const byCall = new Map<string, ToolCallText>(
    text.toolCalls.map((c) => [c.toolCallId, c]),
  );
  // A call past the cap of the response is "not shown", never "not received".
  const missing = text.toolCallsTruncated ? NOT_SHOWN : NOT_RECEIVED;
  return new Map(
    rows.map((row) => {
      const spans = row.spans
        .map((s) => byCall.get(s.id))
        .filter((c): c is ToolCallText => c !== undefined);
      const items = new Map<number, TextValue>();
      for (const span of spans) {
        for (const item of span.items) {
          const held = items.get(item.rank);
          if (held === undefined || held.state === "not_received") {
            items.set(item.rank, item.content);
          }
        }
      }
      return [
        row.id,
        {
          input: firstHeld(spans.map((s) => s.input)) ?? missing,
          output: firstHeld(spans.map((s) => s.output)) ?? missing,
          error: firstHeld(spans.map((s) => s.error)) ?? missing,
          items,
        },
      ];
    }),
  );
}

/** Why the input of a turn does not tell its question. */
const NOT_FOUND_REASONS: Record<NonNullable<TextValue["reason"]>, string> = {
  answered: "the model already answered the person's last message.",
  no_person: "the input holds no message of the person.",
  no_role: "the messages of the input name no role.",
  cut_after: "the end of the input was cut, so later messages are lost.",
  cut_before: "the person's message is lost with the cut part of the input.",
};

/**
 * Why a text is missing, in one line; null when there is text. `undefined` means the texts are
 * loading, null that they could not be loaded.
 */
export function textReason(
  v: TextValue | null | undefined,
  storeText: boolean,
  retentionDays: number,
): string | null {
  if (v === undefined) return "Loading text…";
  if (v === null) return "Text could not be loaded.";
  switch (v.state) {
    case "stored":
    case "truncated":
      return null;
    case "not_found":
      return v.reason === undefined
        ? "No question found."
        : `No question: ${NOT_FOUND_REASONS[v.reason]}`;
    case "expired":
      return `Text expired: the project keeps text ${plural(retentionDays, "day")}.`;
    case "over_cap":
      return `Not stored: this step sent more text than the size cap (${formatBytes(v.bytes ?? 0)} here).`;
    case "not_shown":
      return "Not shown: the turn has more text than one page holds, or its format could not be read.";
    case "no_text":
      return "No text: the message held no text.";
    case "not_received":
      return storeText
        ? "No text received: the instrumentation may not record it."
        : "Not stored: Store text is off for this project.";
  }
  return null;
}

/** A question the input does not tell, or one of which the kept part holds no text. */
function unknownQuestion(v: TextValue): boolean {
  return v.state === "not_found" || (v.state === "truncated" && v.text === "");
}

/** The line that stands for a question with no text to show; null when there is one. */
export function questionReason(
  v: TextValue | null | undefined,
  storeText: boolean,
  retentionDays: number,
): string | null {
  if (v?.state === "truncated" && v.text === "") {
    return "No question: the kept part of it holds no text.";
  }
  return textReason(v, storeText, retentionDays);
}

/** The note for a text cut at the per-attribute cap; null when nothing of the stored value was left out. */
export function truncatedNote(v: TextValue): string | null {
  if (v.state !== "truncated" && v.state !== "not_found") return null;
  // With no kept size, nothing of a stored value was cut.
  if (v.keptBytes === undefined && (v.state === "not_found" || !v.text)) {
    return null;
  }
  const kept = v.keptBytes ?? utf8Bytes(v.text ?? "");
  const received = v.bytes ?? 0;
  if (kept >= received) return null;
  return `First ${formatBytes(kept)} of ${formatBytes(received)} kept.`;
}

/** How a question is named where only its text is shown. */
export function questionName(v: TextValue): string {
  if (v.text) return v.text;
  if (v.text === null) return "a question with no stored text";
  return unknownQuestion(v)
    ? "a question that is not known"
    : "a question with no text";
}

/** A string, a punctuation mark or a literal of JSON, as it is written. */
const JSON_TOKEN = /"[^"\\]*(?:\\.[^"\\]*)*"|[{}[\],:]|[^\s{}[\],:"]+/g;
/** Past this depth a line is not indented further, so that a deeply nested value stays small. */
const MAX_INDENT = 40;

/**
 * A stored value as it is read: JSON with line breaks and indentation, every token as it is stored; anything
 * else, and JSON that was cut, as it is.
 */
export function prettyValue(text: string): string {
  if (!/^\s*[[{]/.test(text)) return text;
  try {
    JSON.parse(text);
  } catch {
    return text;
  }
  const out: string[] = [];
  let depth = 0;
  let previous = "";
  const line = (): string => `\n${"  ".repeat(Math.min(depth, MAX_INDENT))}`;
  for (const [token] of text.matchAll(JSON_TOKEN)) {
    const opened = previous === "{" || previous === "[";
    if (token === "}" || token === "]") {
      depth -= 1;
      if (!opened) out.push(line());
    } else if (opened || previous === ",") out.push(line());
    else if (previous === ":") out.push(" ");
    if (token === "{" || token === "[") depth += 1;
    out.push(token);
    previous = token;
  }
  return out.join("");
}
