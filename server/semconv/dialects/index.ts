/**
 * The core's knowledge of the external conventions, one file per dialect: the content keys the ingest gate removes
 * before the ledger, and the compatibility table the projection reads (`toCanonical`). See `types.ts`.
 */
import { langfuse } from "./langfuse.ts";
import { openinference } from "./openinference.ts";
import { openllmetry } from "./openllmetry.ts";
import { otel_core } from "./otel-core.ts";
import { otel_genai } from "./otel-genai.ts";
import { END_USER_ID } from "../generated.ts";
import type { ContentKind, Dialect } from "./types.ts";

export type { ContentKind, Dialect } from "./types.ts";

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

/**
 * The attributes that name the end user: `ctxflow.end_user.id` and every compat source that maps to
 * it, in any dialect. Only plain copy rows are allowed: the end-user lookup of the ledger reads raw
 * attributes. One definition for the projection and for the end-user lookup of the ledger.
 */
export function endUserKeys(): ReadonlySet<string> {
  const keys = new Set<string>([END_USER_ID]);
  for (const dialect of DIALECTS) {
    for (const row of dialect.compat) {
      if (row.target !== END_USER_ID) continue;
      // The lookup reads raw span attributes: a row that does more would drift from the projection.
      if (
        row.from !== undefined ||
        row.when !== undefined ||
        row.transform !== undefined
      )
        throw new Error(
          `${dialect.name}: the compat row "${row.source}" -> ${END_USER_ID} must be a plain span-attribute copy`,
        );
      keys.add(row.source);
    }
  }
  return keys;
}
