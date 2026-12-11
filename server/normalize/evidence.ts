/**
 * Evidence and key helpers shared by the stages that fold drafts (`dedup.ts`, `aggregate.ts`,
 * `store.ts`).
 */
import { type Provenance, STUB_METHOD } from "../trace/types";

/** Sorted union of two evidence lists. */
export function unionSeqs(
  a: readonly number[],
  b: readonly number[],
): number[] {
  return [...new Set([...a, ...b])].sort((x, y) => x - y);
}

/**
 * Collapses drafts of the same natural key into one, in the order given. The first draft keeps
 * its provenance (unless it is a parent stub and a later draft is not: see `STUB_METHOD`), `combine` (default: keep the first) decides the other fields, and the evidence
 * of every draft is united (sorted, no repeats). Never drop a draft without combining it: time
 * ranges and attributes of the others must survive the collapse.
 */
export function mergeByKey<T extends { prov: Provenance }>(
  drafts: readonly T[],
  key: (draft: T) => string,
  combine: (kept: T, next: T) => T = (kept) => kept,
): T[] {
  const byKey = new Map<string, T>();
  for (const draft of drafts) {
    const k = key(draft);
    const kept = byKey.get(k);
    if (kept === undefined) {
      byKey.set(k, { ...draft, prov: sortedProv(draft.prov) });
      continue;
    }
    const merged = combine(kept, draft);
    // Provenance: the first non-stub draft wins; if none, the first stub (associative).
    const from =
      kept.prov.method === STUB_METHOD && draft.prov.method !== STUB_METHOD
        ? draft.prov
        : kept.prov;
    byKey.set(k, {
      ...merged,
      prov: {
        ...from,
        evidenceSeqs: unionSeqs(
          kept.prov.evidenceSeqs,
          draft.prov.evidenceSeqs,
        ),
      },
    });
  }
  return [...byKey.values()];
}

function sortedProv(prov: Provenance): Provenance {
  return { ...prov, evidenceSeqs: unionSeqs(prov.evidenceSeqs, []) };
}
