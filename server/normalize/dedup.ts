import {
  emptyEntities,
  type Entities,
  type Provenance,
  type TurnDraft,
  STUB_METHOD,
} from "./types";

/** Sorted union of two evidence lists. */
export function unionSeqs(
  a: readonly number[],
  b: readonly number[],
): number[] {
  return [...new Set([...a, ...b])].sort((x, y) => x - y);
}

/** Entities that depend on one trace and are rebuilt from all its spans. */
export type TraceEntities = Pick<
  Entities,
  "turns" | "toolCalls" | "contextItems"
>;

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

const minDate = (a?: Date, b?: Date): Date | undefined =>
  a === undefined || (b !== undefined && b < a) ? b : a;
const maxDate = (a?: Date, b?: Date): Date | undefined =>
  a === undefined || (b !== undefined && b > a) ? b : a;

/** Two drafts of one turn (same span, two dialects): the first wins, the time range is the union. */
function combineTurns(kept: TurnDraft, next: TurnDraft): TurnDraft {
  const out: TurnDraft = { ...kept };
  const startedAt = minDate(kept.startedAt, next.startedAt);
  const endedAt = maxDate(kept.endedAt, next.endedAt);
  if (startedAt !== undefined) out.startedAt = startedAt;
  if (endedAt !== undefined) out.endedAt = endedAt;
  return out;
}

/**
 * Stage `dedup` (T6 fills it): unites the drafts that describe the same thing across the spans
 * of ONE trace. For now it is the identity merge by natural key (first draft wins, the evidence
 * and time ranges of the others are added) plus the turn rule: a trace has one turn, its
 * earliest root agent span (an agent span whose parent is not an agent span of the trace). Tool
 * calls and context items of a trace without a turn are dropped; they are rebuilt when the
 * turn's span arrives, because the runner always rebuilds a trace from all its spans. Aggregate
 * entities (agent, principal, conversation, signal) are not part of this stage: see `aggregate.ts`.
 */
export function dedup(drafts: readonly Entities[]): TraceEntities {
  const all = emptyEntities();
  for (const d of drafts) {
    all.turns.push(...d.turns);
    all.toolCalls.push(...d.toolCalls);
    all.contextItems.push(...d.contextItems);
  }
  const turns = mergeByKey(
    all.turns,
    (t) => `${t.traceId}/${t.rootSpanId}`,
    combineTurns,
  );
  const turnSpans = new Set(turns.map((t) => `${t.traceId}/${t.rootSpanId}`));
  const roots = turns
    .filter((t) => !turnSpans.has(`${t.traceId}/${t.parentSpanId}`))
    .sort(
      (a, b) =>
        (a.startedAt?.getTime() ?? 0) - (b.startedAt?.getTime() ?? 0) ||
        a.rootSpanId.localeCompare(b.rootSpanId),
    );
  const turnByTrace = new Map<string, (typeof roots)[number]>();
  for (const t of roots) {
    if (!turnByTrace.has(t.traceId)) turnByTrace.set(t.traceId, t);
  }
  return {
    turns: [...turnByTrace.values()],
    toolCalls: mergeByKey(
      all.toolCalls.filter((t) => turnByTrace.has(t.traceId)),
      (t) => `${t.traceId}/${t.spanRef}`,
    ),
    contextItems: mergeByKey(
      all.contextItems.filter((c) => turnByTrace.has(c.traceId)),
      (c) => `${c.traceId}/${c.toolSpanRef}/${c.rank}`,
    ),
  };
}
