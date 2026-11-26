/**
 * Which stored text plays which part of a turn (ADR-014), for display only. Every key here must
 * be a content key of the semantic conventions (`contentKind` is `drop`): a key the registry no
 * longer lists fails at load instead of silently showing nothing.
 */
import { contentKind } from "../semconv";

/** Input of a span (prompt, tool arguments), first match wins. */
export const INPUT_KEYS = [
  "input.value",
  "gen_ai.input.messages",
  "gen_ai.tool.call.arguments",
  "traceloop.entity.input",
  "gen_ai.prompt",
] as const;

/** Output of a span (answer, tool result), first match wins. */
export const OUTPUT_KEYS = [
  "output.value",
  "gen_ai.output.messages",
  "gen_ai.tool.call.result",
  "traceloop.entity.output",
  "gen_ai.completion",
] as const;

/** Text of the retrieved item of rank `{i}` (the documents a retrieval or a rerank returned). */
const ITEM_CONTENT_FORMATS = [
  "retrieval.documents.{i}.document.content",
  "reranker.output_documents.{i}.document.content",
] as const;

/** Keys that hold the text of the item of rank `rank`, first match wins. */
export function itemContentKeys(rank: number): string[] {
  return ITEM_CONTENT_FORMATS.map((f) => f.replace("{i}", String(rank)));
}

/** Keys of item texts, any rank (the formats with `{i}` as a number). */
const ITEM_CONTENT_KEY = new RegExp(
  `^(?:${ITEM_CONTENT_FORMATS.map((f) =>
    f.replace(/[.]/g, "\\.").replace("{i}", "\\d+"),
  ).join("|")})$`,
);

/** True for an input or output key (prompt, answer, tool arguments and results). */
export function isInputOutputKey(key: string): boolean {
  return (
    (INPUT_KEYS as readonly string[]).includes(key) ||
    (OUTPUT_KEYS as readonly string[]).includes(key)
  );
}

/** True for the key of an item text, any rank. */
export function isItemTextKey(key: string): boolean {
  return ITEM_CONTENT_KEY.test(key);
}

for (const key of [...INPUT_KEYS, ...OUTPUT_KEYS, ...itemContentKeys(0)]) {
  if (contentKind(key) !== "drop") {
    throw new Error(`text roles: ${key} is not a content key of the registry`);
  }
}
