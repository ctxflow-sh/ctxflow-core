/**
 * The core's knowledge of the external conventions, one file per dialect: the content keys the ingest gate removes
 * before the ledger, and the compatibility table the projection reads (`toCanonical`). See `types.ts`.
 */
import { langfuse } from "./langfuse.ts";
import { openinference } from "./openinference.ts";
import { openllmetry } from "./openllmetry.ts";
import { otel_core } from "./otel-core.ts";
import { otel_genai } from "./otel-genai.ts";
import type { CompatRow, ContentKind, Dialect } from "./types.ts";

export type { CompatRow, ContentKind, Dialect } from "./types.ts";

/**
 * Dialects in precedence order: when two rows of different dialects give the same `ctxflow.*` attribute to one
 * span, the earlier dialect wins. (A span that carries our own attribute never reads a row.)
 */
export const DIALECTS: readonly Dialect[] = [
  otel_genai,
  openinference,
  openllmetry,
  langfuse,
  otel_core,
];

/** Regex of a content pattern: `*` is one segment, and the key or any sub-key of it matches. */
function patternRegex(pattern: string): RegExp {
  const segments = pattern
    .split(".")
    .map((s) => (s === "*" ? "[^.]+" : s.replace(/[\\^$+?()[\]{}|]/g, "\\$&")));
  return new RegExp(`^${segments.join("\\.")}(?:\\..+)?$`);
}

const CONTENT_MATCHERS = DIALECTS.flatMap((d) =>
  d.content.map((c) => ({
    regex: patternRegex(c.pattern),
    kind: c.kind ?? "drop",
  })),
);

/** `drop` if a drop pattern of any dialect matches the key, else `filter`, else `null`. */
export function contentKind(key: string): ContentKind | null {
  let kind: ContentKind | null = null;
  for (const m of CONTENT_MATCHERS) {
    if (!m.regex.test(key)) continue;
    if (m.kind === "drop") return "drop";
    kind = "filter";
  }
  return kind;
}

/** True if the key carries content in any dialect (`drop` or `filter`). */
export function isContentKey(key: string): boolean {
  return contentKind(key) !== null;
}

/** The rows of every dialect, in dialect order and then row order. */
export const COMPAT_ROWS: readonly CompatRow[] = DIALECTS.flatMap(
  (d) => d.compat,
);
