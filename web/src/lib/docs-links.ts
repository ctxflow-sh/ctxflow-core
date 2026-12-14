/**
 * Links from "needs ..." texts to the docs site page that explains the integration. One place maps
 * signal ids and lineage reason codes to guide URLs.
 */
import { DOCS, signalGuidePath } from "#shared/docs";
import type { C4ReasonCode, C6ReasonCode } from "#shared/lineage";

/** Guide URL by lineage reason code. */
const REASON_GUIDE: Partial<Record<C4ReasonCode | C6ReasonCode, string>> = {
  no_index_signal: DOCS.ingestion,
  never_observed: DOCS.sourceIdentity,
  no_source_signal: DOCS.ingestion,
  source_not_observed: DOCS.sourceIdentity,
  source_level_n1: DOCS.sourceIdentity,
  no_published_hash: DOCS.sourceIdentity,
  no_item_hash: DOCS.sourceIdentity,
};

/** Guide URL for a linked signal id (`S10`) or a reason code (`no_item_hash`); null when none applies. */
export function guideHref(key: string): string | null {
  if (key === "S9" || key === "S10") return signalGuidePath(key);
  return (REASON_GUIDE as Record<string, string | undefined>)[key] ?? null;
}

/** A piece of a text; `href` is set on the pieces that are a linked signal id. */
export interface TextPart {
  text: string;
  href: string | null;
}

const SIGNAL_TOKEN = /\b(index writes|source reads)\b/gi;
const SIGNAL_OF_NAME: Record<string, string> = {
  "index writes": "S9",
  "source reads": "S10",
};

/** Splits `text` so every mention of a signal that has a guide section is a linked piece. */
export function linkSignals(text: string): TextPart[] {
  const parts: TextPart[] = [];
  let last = 0;
  for (const m of text.matchAll(SIGNAL_TOKEN)) {
    const href = guideHref(SIGNAL_OF_NAME[(m[1] ?? "").toLowerCase()] ?? "");
    if (href === null) continue;
    if (m.index > last)
      parts.push({ text: text.slice(last, m.index), href: null });
    parts.push({ text: m[1] ?? "", href });
    last = m.index + (m[1]?.length ?? 0);
  }
  if (last < text.length) parts.push({ text: text.slice(last), href: null });
  return parts;
}
