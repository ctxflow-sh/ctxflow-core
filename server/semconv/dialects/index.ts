/**
 * The core's knowledge of the external conventions, one file per dialect: the content keys the ingest gate removes
 * before the ledger, and the compatibility table the projection reads (`toCanonical`). See `types.ts`.
 */
import { langfuse } from "./langfuse.ts";
import { openinference } from "./openinference.ts";
import { openllmetry } from "./openllmetry.ts";
import { otel_core } from "./otel-core.ts";
import { otel_genai } from "./otel-genai.ts";
import { vercel_ai } from "./vercel-ai.ts";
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
  vercel_ai,
  otel_core,
];

/** Regex of a content pattern: `*` is one segment, and the key or any sub-key of it matches. */
function patternRegex(pattern: string): RegExp {
  const segments = pattern
    .split(".")
    .map((s) => (s === "*" ? "[^.]+" : s.replace(/[\\^$+?()[\]{}|]/g, "\\$&")));
  return new RegExp(`^${segments.join("\\.")}(?:\\..+)?$`);
}

interface ContentMatcher {
  regex: RegExp;
  kind: ContentKind;
  /** Literal first segment of the pattern, or null when it starts with `*`. */
  head: string | null;
}

const CONTENT_MATCHERS: readonly ContentMatcher[] = DIALECTS.flatMap((d) =>
  d.content.map((c) => {
    const head = c.pattern.split(".")[0] ?? "";
    return {
      regex: patternRegex(c.pattern),
      kind: c.kind ?? "drop",
      head: head === "*" ? null : head,
    };
  }),
);

/** Matchers by the first segment of their pattern, and those that start with `*`. */
const MATCHERS_BY_HEAD = new Map<string, ContentMatcher[]>();
const WILDCARD_MATCHERS: ContentMatcher[] = [];
for (const m of CONTENT_MATCHERS) {
  if (m.head === null) WILDCARD_MATCHERS.push(m);
  else
    MATCHERS_BY_HEAD.set(m.head, [...(MATCHERS_BY_HEAD.get(m.head) ?? []), m]);
}

/** Most segments of a content pattern. */
const MAX_PATTERN_SEGMENTS = Math.max(
  ...DIALECTS.flatMap((d) => d.content.map((c) => c.pattern.split(".").length)),
);

/** `drop` if a drop pattern of any dialect matches the key, else `filter`, else `null`. */
export function contentKind(key: string): ContentKind | null {
  return kindOfMatchers(CONTENT_MATCHERS, key);
}

function kindOfMatchers(
  matchers: readonly ContentMatcher[],
  key: string,
): ContentKind | null {
  let kind: ContentKind | null = null;
  for (const m of matchers) {
    if (!m.regex.test(key)) continue;
    if (m.kind === "drop") return "drop";
    kind = "filter";
  }
  return kind;
}

/**
 * {@link contentKind} of `keys.slice(from).join(".")`, for a path of keys, at a cost that does not
 * grow with the length of the path: only the matchers whose first segment is the first segment of
 * the path are tried, and only on the first keys. A pattern matches on its own segments and what
 * follows them, so the keys past `MAX_PATTERN_SEGMENTS + 2` cannot change the answer (each key is
 * at least one segment). One difference: the tail of a pattern (`.+`) does not match a line break,
 * so a path whose later keys contain `\n` can match here and not in the full join. The result is
 * stricter (more `drop`), never weaker.
 */
export function contentKindFrom(
  keys: readonly string[],
  from: number,
): ContentKind | null {
  const first = keys[from] ?? "";
  const dot = first.indexOf(".");
  const head = dot < 0 ? first : first.slice(0, dot);
  const byHead = MATCHERS_BY_HEAD.get(head);
  if (byHead === undefined && WILDCARD_MATCHERS.length === 0) return null;
  const path = keys.slice(from, from + MAX_PATTERN_SEGMENTS + 2).join(".");
  const kind = kindOfMatchers(byHead ?? [], path);
  if (kind === "drop") return kind;
  const wild = kindOfMatchers(WILDCARD_MATCHERS, path);
  return wild ?? kind;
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
