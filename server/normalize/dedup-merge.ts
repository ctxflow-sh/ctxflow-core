/**
 * Field-by-field merge of drafts that describe one operation (the `dedup` stage). The dialect
 * with the most information wins each field: drafts are ranked (`declared` over `observed`, then
 * the outermost span), a field comes from the best draft that has it (a null never beats a
 * value; `unset` status counts as null), and the evidence of every draft is kept.
 */
import { unionSeqs } from "./evidence";
import type { SpanIndex } from "./trace-index";
import { definedUsage, pickServerName, type UsageFields } from "../trace/values";
import type {
  Confidence,
  ContextItemDraft,
  LlmCallDraft,
  Provenance,
  SpanStatus,
  ToolCallDraft,
  ToolKind,
  TurnDraft,
} from "../trace/types";

const CONFIDENCE_RANK: Record<Confidence, number> = {
  verified: 3,
  declared: 2,
  observed: 1,
  unresolved: 0,
};

/** Names an adapter falls back to when the span does not say; any other name is better. */
export const GENERIC_TOOL_NAMES: ReadonlySet<string> = new Set([
  "retrieval",
  "rerank",
  "unknown",
]);

const KIND_ORDER: readonly ToolKind[] = ["retrieval", "rerank", "tool"];

/** Best first: higher confidence, then the outermost span, then the earliest, then span id. */
function rank<T extends { prov: Provenance }>(
  drafts: readonly T[],
  index: SpanIndex,
  spanOf: (draft: T) => string,
  startOf: (draft: T) => Date | undefined,
): T[] {
  return [...drafts].sort(
    (a, b) =>
      CONFIDENCE_RANK[b.prov.confidence] - CONFIDENCE_RANK[a.prov.confidence] ||
      index.depth(spanOf(a)) - index.depth(spanOf(b)) ||
      (startOf(a)?.getTime() ?? 0) - (startOf(b)?.getTime() ?? 0) ||
      spanOf(a).localeCompare(spanOf(b)) ||
      a.prov.adapter.localeCompare(b.prov.adapter),
  );
}

/** First value the getter finds in the ranked drafts (a value the `skip` test rejects is a last resort). */
function pick<T, V>(
  ranked: readonly T[],
  get: (draft: T) => V | undefined,
  skip: (value: V) => boolean = () => false,
): V | undefined {
  let fallback: V | undefined;
  for (const d of ranked) {
    const v = get(d);
    if (v === undefined) continue;
    if (!skip(v)) return v;
    fallback ??= v;
  }
  return fallback;
}

const isUnset = (s: SpanStatus): boolean => s === "unset";

/** Provenance of the best draft, citing the evidence of all. */
function mergedProv(ranked: readonly { prov: Provenance }[]): Provenance {
  const best = ranked[0];
  if (best === undefined) throw new Error("merge of no drafts");
  return {
    ...best.prov,
    evidenceSeqs: ranked.reduce<number[]>(
      (acc, d) => unionSeqs(acc, d.prov.evidenceSeqs),
      [],
    ),
  };
}

/** Earliest and latest of the dates the getters give. */
function range<T>(
  drafts: readonly T[],
  start: (draft: T) => Date | undefined,
  end: (draft: T) => Date | undefined,
): { startedAt?: Date; endedAt?: Date } {
  const starts = drafts.flatMap((d) => start(d) ?? []);
  const ends = drafts.flatMap((d) => end(d) ?? []);
  const out: { startedAt?: Date; endedAt?: Date } = {};
  if (starts.length > 0)
    out.startedAt = new Date(Math.min(...starts.map(Number)));
  if (ends.length > 0) out.endedAt = new Date(Math.max(...ends.map(Number)));
  return out;
}

/**
 * The sub-counts (cache and reasoning tokens) and the provider of the best drafts that have them.
 * Nothing in `dedup` reads them: they are kept so that the span append (`span` row) merges them
 * with the same ranking as the model and the tokens.
 */
function usageExtras(
  ranked: readonly (LlmCallDraft | TurnDraft)[],
): UsageFields {
  return definedUsage({
    tokensCacheRead: pick(ranked, (d) => d.tokensCacheRead),
    tokensCacheWrite: pick(ranked, (d) => d.tokensCacheWrite),
    tokensReasoning: pick(ranked, (d) => d.tokensReasoning),
    provider: pick(ranked, (d) => d.provider),
  });
}

/** One tool call from drafts of one operation; `spanRef` is the outermost span. */
export function mergeToolCalls(
  drafts: readonly ToolCallDraft[],
  index: SpanIndex,
): ToolCallDraft {
  const ranked = rank(
    drafts,
    index,
    (d) => d.spanRef,
    (d) => d.startedAt,
  );
  const named = ranked.filter((d) => !GENERIC_TOOL_NAMES.has(d.toolName));
  const outer = [...drafts].sort(
    (a, b) =>
      index.depth(a.spanRef) - index.depth(b.spanRef) ||
      a.spanRef.localeCompare(b.spanRef),
  )[0];
  const top = ranked[0];
  if (top === undefined || outer === undefined)
    throw new Error("merge of no drafts");
  const out: ToolCallDraft = {
    traceId: top.traceId,
    spanRef: outer.spanRef,
    parentSpanId: outer.parentSpanId,
    toolName: (named[0] ?? top).toolName,
    kind: KIND_ORDER.find((k) => drafts.some((d) => d.kind === k)) ?? "tool",
    side: top.side,
    remote: drafts.some((d) => d.remote),
    ...range(
      drafts,
      (d) => d.startedAt,
      (d) => d.endedAt,
    ),
    prov: mergedProv(ranked),
  };
  const status = pick(ranked, (d) => d.status, isUnset);
  if (status !== undefined) out.status = status;
  const pairId = pick(ranked, (d) => d.pairId);
  if (pairId !== undefined) out.pairId = pairId;
  const serverName = pickServerName(ranked.map((d) => d.serverName));
  if (serverName !== undefined) out.serverName = serverName;
  const declared = pick(ranked, (d) => d.declaredOperation);
  if (declared !== undefined) out.declaredOperation = declared;
  return out;
}

/** One LLM call from drafts of one operation (nested spans or two dialects). */
export function mergeLlmCalls(
  drafts: readonly LlmCallDraft[],
  index: SpanIndex,
): LlmCallDraft {
  const ranked = rank(
    drafts,
    index,
    (d) => d.spanId,
    (d) => d.startedAt,
  );
  const top = ranked[0];
  if (top === undefined) throw new Error("merge of no drafts");
  const out: LlmCallDraft = {
    traceId: top.traceId,
    spanId: top.spanId,
    parentSpanId: top.parentSpanId,
    ...range(
      drafts,
      (d) => d.startedAt,
      (d) => d.endedAt,
    ),
    prov: mergedProv(ranked),
  };
  const model = pick(ranked, (d) => d.model);
  const tokensIn = pick(ranked, (d) => d.tokensIn);
  const tokensOut = pick(ranked, (d) => d.tokensOut);
  const operation = pick(ranked, (d) => d.operation);
  if (model !== undefined) out.model = model;
  if (tokensIn !== undefined) out.tokensIn = tokensIn;
  if (tokensOut !== undefined) out.tokensOut = tokensOut;
  if (operation !== undefined) out.operation = operation;
  return { ...out, ...usageExtras(ranked) };
}

/** One turn from drafts of one span, or of the same turn seen by several dialects. */
export function mergeTurns(
  drafts: readonly TurnDraft[],
  index: SpanIndex,
  root: TurnDraft,
): TurnDraft {
  const ranked = rank(
    [root, ...drafts.filter((d) => d !== root)],
    index,
    (d) => d.rootSpanId,
    (d) => d.startedAt,
  );
  const out: TurnDraft = {
    ...root,
    ...usageExtras(ranked),
    kind: ranked.some((d) => d.kind === "agent") ? "agent" : "chain",
    ...range(
      ranked,
      (d) => d.startedAt,
      (d) => d.endedAt,
    ),
    prov: mergedProv(ranked),
  };
  const fields = {
    conversationKey: pick(ranked, (d) => d.conversationKey),
    serviceName: pick(ranked, (d) => d.serviceName),
    tokensIn: pick(ranked, (d) => d.tokensIn),
    tokensOut: pick(ranked, (d) => d.tokensOut),
    model: pick(ranked, (d) => d.model),
    status: pick(ranked, (d) => d.status, isUnset),
  };
  if (fields.conversationKey !== undefined)
    out.conversationKey = fields.conversationKey;
  if (fields.serviceName !== undefined) out.serviceName = fields.serviceName;
  if (fields.tokensIn !== undefined) out.tokensIn = fields.tokensIn;
  if (fields.tokensOut !== undefined) out.tokensOut = fields.tokensOut;
  if (fields.model !== undefined) out.model = fields.model;
  if (fields.status !== undefined) out.status = fields.status;
  return out;
}

/** Same document seen by two sources: the best one wins each field, the evidence is united. */
function mergeItems(ranked: readonly ContextItemDraft[]): ContextItemDraft {
  const top = ranked[0];
  if (top === undefined) throw new Error("merge of no drafts");
  const out: ContextItemDraft = { ...top, prov: mergedProv(ranked) };
  const score = pick(ranked, (d) => d.score);
  const declaredC1 = pick(ranked, (d) => d.declaredC1);
  const contentHash = pick(ranked, (d) => d.contentHash);
  const textHash = pick(ranked, (d) => d.textHash);
  const verifiable = pick(ranked, (d) => d.verifiable);
  const identified = pick(ranked, (d) => d.identified);
  if (textHash !== undefined) out.textHash = textHash;
  if (verifiable !== undefined) out.verifiable = verifiable;
  if (identified !== undefined) out.identified = identified;
  if (score !== undefined) out.score = score;
  if (declaredC1 !== undefined) out.declaredC1 = declaredC1;
  if (contentHash !== undefined) out.contentHash = contentHash;
  return out;
}

/**
 * Items of one tool call, whose spans were merged. The best source span (highest confidence,
 * then the outermost) fixes the ranks and the documents; another source only completes an item
 * that has the same `item_ref` at the same rank (score, C1, hash, evidence). A source that
 * lists other documents is ignored, so a retriever and its inner retriever never mix lists.
 *
 * `twins` maps the spans that were joined as sibling retrievals (two instrumentations of one call,
 * same content hashes) to their group. Only a twin of the best source is matched by content hash:
 * each item takes the first unused item of the twin with an equal hash, at any rank. Refs: the
 * best source's, unless they repeat within the list (two chunks of one document share a source
 * id) and a twin's are all distinct, which then give the refs (chunk-level joins need unique refs).
 */
export function mergeItemSources(
  items: readonly ContextItemDraft[],
  index: SpanIndex,
  twins: ReadonlyMap<string, string> = new Map(),
): ContextItemDraft[] {
  const sources = rank(
    items,
    index,
    (d) => d.toolSpanRef,
    () => undefined,
  )
    .map((d) => d.toolSpanRef)
    .filter((s, i, all) => all.indexOf(s) === i);
  const base = sources[0];
  if (base === undefined) return [];
  const group = twins.get(base);
  // Hash and ref of a source's items, one per rank, sorted: undefined when one item has no hash.
  const signature = (source: string): string | undefined => {
    const byRank = new Map(
      items
        .filter((d) => d.toolSpanRef === source)
        .map((d) => [d.rank, `${d.contentHash ?? ""}\u0000${d.itemRef}`]),
    );
    const parts = [...byRank.values()];
    return parts.some((p) => p.startsWith("\u0000"))
      ? undefined
      : parts.sort().join("\n");
  };
  // The twins of the best source, and the spans nested under one of them that list the same
  // documents (same hashes and refs: an inner `_retrieve`; a nested retriever of other documents
  // is not a twin, even with the same text).
  const twinSources = sources.filter((s) => {
    if (s === base || group === undefined) return false;
    if (twins.get(s) === group) return true;
    const outer = index.findAncestor(s, (a) => twins.get(a) === group);
    const own = signature(s);
    return outer !== undefined && own !== undefined && own === signature(outer);
  });
  // One ref per rank (a span two adapters describe lists each item twice); all distinct.
  const unique = (source: string): boolean => {
    const byRank = new Map(
      items
        .filter((d) => d.toolSpanRef === source)
        .map((d) => [d.rank, d.itemRef]),
    );
    return new Set(byRank.values()).size === byRank.size;
  };
  const refSource = [base, ...twinSources].find(unique) ?? base;
  // Taken (twin span, rank) pairs: a span described by two adapters has two drafts per rank.
  const used = new Set<string>();
  const twinMatch = (top: ContextItemDraft): ContextItemDraft[] =>
    top.contentHash === undefined
      ? []
      : twinSources.flatMap((s) => {
          const hit = items
            .filter(
              (d) =>
                d.toolSpanRef === s &&
                d.contentHash === top.contentHash &&
                !used.has(`${s}\u0000${d.rank}`),
            )
            .sort((a, b) => a.rank - b.rank)[0];
          if (hit === undefined) return [];
          used.add(`${s}\u0000${hit.rank}`);
          return items.filter(
            (d) => d.toolSpanRef === s && d.rank === hit.rank,
          );
        });
  const ranks = [
    ...new Set(items.filter((d) => d.toolSpanRef === base).map((d) => d.rank)),
  ].sort((a, b) => a - b);
  return ranks.flatMap((r) => {
    const atRank = rank(
      items.filter((d) => d.rank === r && !twinSources.includes(d.toolSpanRef)),
      index,
      (d) => d.toolSpanRef,
      () => undefined,
    );
    const top = atRank.find((d) => d.toolSpanRef === base);
    if (top === undefined) return [];
    const same = [
      ...atRank.filter((d) => d.itemRef === top.itemRef),
      ...twinMatch(top),
    ];
    const ranked = rank(
      same,
      index,
      (d) => d.toolSpanRef,
      () => undefined,
    );
    const out = mergeItems(ranked);
    const refItem = same.find((d) => d.toolSpanRef === refSource);
    return [refItem === undefined ? out : { ...out, itemRef: refItem.itemRef }];
  });
}
