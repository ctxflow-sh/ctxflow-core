/**
 * Links from "needs ..." texts to the customer guide that explains the integration. One place
 * maps signal ids and lineage reason codes to anchors of the edge quickstart (`/docs/quickstart`).
 */
import type { SignalId } from "#shared/capabilities";
import { SIGNAL_GUIDE_ANCHOR } from "#shared/docs";
import type { C4ReasonCode, C6ReasonCode } from "#shared/lineage";

const QUICKSTART = "/docs/quickstart";

/** Anchor of the guide section by signal id. */
const SIGNAL_ANCHOR: Partial<Record<SignalId, string>> = {
  S9: SIGNAL_GUIDE_ANCHOR.S9,
  S10: SIGNAL_GUIDE_ANCHOR.S10,
};

/** Anchor of the guide section by lineage reason code. */
const REASON_ANCHOR: Partial<Record<C4ReasonCode | C6ReasonCode, string>> = {
  no_index_signal: "source-hash",
  never_observed: "source-hash",
  no_source_signal: "source-hash",
  source_not_observed: "source-hash",
  source_level_n1: "observer-source",
  no_published_hash: "source-hash",
  no_item_hash: "source-hash",
  hash_not_comparable: "source-hash",
};

/** Guide URL for a signal id (`S10`) or a reason code (`no_item_hash`); null when none applies. */
export function guideHref(key: string): string | null {
  const anchor =
    (SIGNAL_ANCHOR as Record<string, string | undefined>)[key] ??
    (REASON_ANCHOR as Record<string, string | undefined>)[key];
  return anchor === undefined ? null : `${QUICKSTART}#${anchor}`;
}

/** A piece of a text; `href` is set on the pieces that are a linked signal id. */
export interface TextPart {
  text: string;
  href: string | null;
}

const SIGNAL_TOKEN = /\b(S(?:9|10))\b/g;

/** Splits `text` so every mention of a signal that has a guide section is a linked piece. */
export function linkSignals(text: string): TextPart[] {
  const parts: TextPart[] = [];
  let last = 0;
  for (const m of text.matchAll(SIGNAL_TOKEN)) {
    const href = guideHref(m[1] ?? "");
    if (href === null) continue;
    if (m.index > last)
      parts.push({ text: text.slice(last, m.index), href: null });
    parts.push({ text: m[1] ?? "", href });
    last = m.index + (m[1]?.length ?? 0);
  }
  if (last < text.length) parts.push({ text: text.slice(last), href: null });
  return parts;
}
