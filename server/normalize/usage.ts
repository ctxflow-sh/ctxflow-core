/**
 * Stage `usage` (M07 T5): turns the usage drafts of the spans of a batch into the rows of
 * `usage_assessment`. Pure, like `dedup`, so a rebuild gives the same rows as an incremental run.
 *
 * Join to the turn. A `ctxflow.usage` span names the turn it scores by TRACE. When the span has a
 * parent in its trace (the edge worker emits it as a child of the turn's root and also links it to
 * the root), the turn is the one of the span's own trace. When it is a root span (a trace of its
 * own), the turn is the one of the trace of its FIRST SPAN LINK. The semconv registry declares
 * no attribute for this and the custody guard rejects unknown `ctxflow.usage.*` keys. A trace has
 * one turn (`dedup`), so the trace id identifies it; the span id of the link is kept as declared
 * (`turn_span_ref`) and is not required to match, because `dedup` may choose or synthesize
 * another root span for the turn.
 * The row stores that trace id and resolves `turn_id` and `context_item_id` when the canonical
 * rows exist (`store.ts`), in either order of arrival: `turn_id` is null while the turn is
 * unknown, `context_item_id` while no item of the turn has the same `item_ref`.
 *
 * Several spans may score the same (turn trace, item ref, scoring method) (the same span sent
 * twice, a re-evaluation): the latest wins, by start time, then trace id, then span id, so the
 * result does not depend on arrival order.
 */
import { unionSeqs } from "./evidence";
import type { UnevaluatedDraft, UsageDraft } from "./types";

/** Key of the natural unique index of `usage_assessment` (without the chain). */
export const usageKey = (
  d: Pick<UsageDraft, "turnTraceId" | "itemRef" | "scoringMethod">,
): string => [d.turnTraceId, d.itemRef, d.scoringMethod].join("\u0000");

/** Total order of the spans that score one key; positive when `a` is later than `b`. */
function compareSources(
  a: Pick<UsageDraft, "startedAt" | "traceId" | "spanRef">,
  b: Pick<UsageDraft, "startedAt" | "traceId" | "spanRef">,
): number {
  const t = a.startedAt.getTime() - b.startedAt.getTime();
  if (t !== 0) return t;
  if (a.traceId !== b.traceId) return a.traceId < b.traceId ? -1 : 1;
  if (a.spanRef === b.spanRef) return 0;
  return a.spanRef < b.spanRef ? -1 : 1;
}

/** One draft per key: the latest span's, citing only that span's evidence. */
function latestPerKey<T extends UsageDraft | UnevaluatedDraft>(
  drafts: readonly T[],
  keyOf: (d: T) => string,
): T[] {
  const best = new Map<string, T>();
  for (const d of drafts) {
    const key = keyOf(d);
    const kept = best.get(key);
    if (kept === undefined || compareSources(d, kept) >= 0) {
      best.set(key, {
        ...d,
        prov: { ...d.prov, evidenceSeqs: unionSeqs(d.prov.evidenceSeqs, []) },
      });
    }
  }
  return [...best.values()];
}

/** One draft per natural key: the latest span's, citing only that span's evidence. */
export function dedupUsage(drafts: readonly UsageDraft[]): UsageDraft[] {
  return latestPerKey(drafts, usageKey);
}

/** Key of the natural unique index of `usage_unevaluated` (without the chain). */
export const unevaluatedKey = (
  d: Pick<UnevaluatedDraft, "turnTraceId"> & { reason: string },
): string => [d.turnTraceId, d.reason].join("\u0000");

/** One draft per (turn trace, reason): the latest span's, by the same order as `dedupUsage`. */
export function dedupUnevaluated(
  drafts: readonly UnevaluatedDraft[],
): UnevaluatedDraft[] {
  return latestPerKey(drafts, unevaluatedKey);
}
