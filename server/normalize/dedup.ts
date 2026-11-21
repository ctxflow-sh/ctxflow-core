import { emptyEntities, type Entities, type Provenance } from "./types";

/** Keeps the first draft of each natural key and unites the evidence of the rest. */
export function mergeByKey<T extends { prov: Provenance }>(
  drafts: readonly T[],
  key: (draft: T) => string,
): T[] {
  const byKey = new Map<string, T>();
  for (const draft of drafts) {
    const k = key(draft);
    const kept = byKey.get(k);
    if (kept === undefined) {
      byKey.set(k, draft);
      continue;
    }
    const seqs = [
      ...new Set([...kept.prov.evidenceSeqs, ...draft.prov.evidenceSeqs]),
    ].sort((a, b) => a - b);
    byKey.set(k, { ...kept, prov: { ...kept.prov, evidenceSeqs: seqs } });
  }
  return [...byKey.values()];
}

/**
 * Stage `dedup` (T6 fills it): unites the drafts that describe the same thing across the spans
 * of ONE trace. For now it is the identity merge by natural key (first draft wins, the evidence of
 * the others is added) plus the turn rule: a trace has one turn, its earliest root agent span (an
 * agent span whose parent is not an agent span of the trace). Tool calls and context items of a
 * trace without a turn are dropped; they are rebuilt when the turn's span arrives, because the
 * runner always rebuilds a trace from all its spans.
 */
export function dedup(drafts: readonly Entities[]): Entities {
  const all = emptyEntities();
  for (const d of drafts) {
    all.agents.push(...d.agents);
    all.principals.push(...d.principals);
    all.conversations.push(...d.conversations);
    all.turns.push(...d.turns);
    all.toolCalls.push(...d.toolCalls);
    all.contextItems.push(...d.contextItems);
    all.signals.push(...d.signals);
  }
  const turns = mergeByKey(all.turns, (t) => `${t.traceId}/${t.rootSpanId}`);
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
    agents: mergeByKey(all.agents, (a) => a.serviceName),
    principals: mergeByKey(all.principals, (p) => p.userRef),
    conversations: mergeByKey(all.conversations, (c) => c.conversationKey),
    turns: [...turnByTrace.values()],
    toolCalls: mergeByKey(
      all.toolCalls.filter((t) => turnByTrace.has(t.traceId)),
      (t) => `${t.traceId}/${t.spanRef}`,
    ),
    contextItems: mergeByKey(
      all.contextItems.filter((c) => turnByTrace.has(c.traceId)),
      (c) => `${c.traceId}/${c.toolSpanRef}/${c.rank}`,
    ),
    signals: mergeByKey(all.signals, (s) => s.signal),
  };
}
