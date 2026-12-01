// Core-facing surface of the generated semantic conventions.
// Code uses the TS data below; content-keys.json is kept for parity with other consumers and tools.

import {
  CHUNKER_VERSION,
  CONVERSATION_TITLE,
  EMBED_MODEL,
  SOURCE_HASH,
  SOURCE_TITLE,
  SOURCE_ID,
  SOURCE_VERSION,
} from "./generated";

export {
  CONVERSATION_TITLE,
  DIALECTS,
  FILTER_ALLOWED_KEYS,
  FILTER_ALLOWED_KEY_PATTERNS,
  SEMCONV_VERSION,
  contentKind,
  isContentKey,
  isGatedKey,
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
  SOURCE_TITLE,
  CHUNKER_VERSION,
  EMBED_MODEL,
] as const;
export type C1Key = (typeof C1_KEYS)[number];

/** What a span declared about a retrieved item: only C1 keys, string values. */
export type DeclaredC1 = Partial<Record<C1Key, string>>;

/** Longest declared title (characters), the same rule as the SDK. */
const MAX_TITLE_CHARS = 256;

/**
 * A declared title (`ctxflow.source_title`, `ctxflow.conversation.title`): the trimmed text when
 * it is a non-empty string of at most 256 characters, else undefined (the value is ignored).
 */
export function titleOf(value: unknown): string | undefined {
  if (typeof value !== "string") return undefined;
  const title = value.trim();
  if (title === "" || Array.from(title).length > MAX_TITLE_CHARS) {
    return undefined;
  }
  return title;
}

/** Keeps the C1 keys with string values of a JSON object; undefined when none is left. */
export function pickC1(value: unknown): DeclaredC1 | undefined {
  if (typeof value !== "object" || value === null || Array.isArray(value)) {
    return undefined;
  }
  const out: DeclaredC1 = {};
  for (const key of C1_KEYS) {
    const v: unknown = Reflect.get(value, key);
    if (typeof v !== "string") continue;
    if (key === SOURCE_TITLE) {
      const title = titleOf(v);
      if (title !== undefined) out[key] = title;
    } else {
      out[key] = v;
    }
  }
  return Object.keys(out).length === 0 ? undefined : out;
}
