// Core-facing surface of the generated semantic conventions.
// Code uses the TS data below; content-keys.json is kept for parity with other consumers and tools.

import {
  CHUNKER_VERSION,
  EMBED_MODEL,
  SOURCE_HASH,
  SOURCE_ID,
  SOURCE_VERSION,
} from "./generated";

export {
  DIALECTS,
  FILTER_ALLOWED_KEYS,
  FILTER_ALLOWED_KEY_PATTERNS,
  SEMCONV_VERSION,
  contentKind,
  isContentKey,
} from "./generated";
export type {
  ContentKind,
  ContentKey,
  Dialect,
  DialectName,
} from "./generated";

/** C1 (source identity and version) keys a context item can declare about the content it got. */
export const C1_KEYS = [
  SOURCE_ID,
  SOURCE_VERSION,
  SOURCE_HASH,
  CHUNKER_VERSION,
  EMBED_MODEL,
] as const;
export type C1Key = (typeof C1_KEYS)[number];

/** What a span declared about a retrieved item: only C1 keys, string values. */
export type DeclaredC1 = Partial<Record<C1Key, string>>;

/** Keeps the C1 keys with string values of a JSON object; undefined when none is left. */
export function pickC1(value: unknown): DeclaredC1 | undefined {
  if (typeof value !== "object" || value === null || Array.isArray(value)) {
    return undefined;
  }
  const out: DeclaredC1 = {};
  for (const key of C1_KEYS) {
    const v: unknown = Reflect.get(value, key);
    if (typeof v === "string") out[key] = v;
  }
  return Object.keys(out).length === 0 ? undefined : out;
}

/**
 * Not in the registry since ADR-016 (their only producer was the SDK with custody on), kept for the
 * core's `usage_unevaluated` rows: an unknown `ctxflow.*` key is left out by the ingest, so nothing
 * reads {@link USAGE_NOT_EVALUATED} until a producer declares it again or the core scores usage.
 */
export const USAGE_NOT_EVALUATED = "ctxflow.usage.not_evaluated";
export const USAGE_SKIPPED_ITEMS = "ctxflow.usage.skipped_items";

/** Reasons a turn was not evaluated for usage. */
export const UsageNotEvaluated = {
  /** The text did not reach the usage evaluator. */
  NO_TEXT: "no_text",
} as const;
export type UsageNotEvaluated =
  (typeof UsageNotEvaluated)[keyof typeof UsageNotEvaluated];
