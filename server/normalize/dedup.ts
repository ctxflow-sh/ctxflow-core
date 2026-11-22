/**
 * Stage `dedup` (M06 T6): unites the drafts that describe the same thing across the spans of ONE
 * trace, and decides the turn of the trace. It is a pure function of the drafts and the span
 * tree, so rebuilding a trace from all its spans always gives the same rows (P6). Aggregate
 * entities (agent, principal, conversation, signal) are not part of this stage: see `aggregate.ts`.
 *
 * Rules:
 * 1. Same operation, many drafts. Drafts of one span (several adapters read it) are one operation.
 *    Then clusters join (`cluster.ts`): a retrieval nested in a tool call or in another retrieval
 *    (LlamaIndex `retrieve` + `_retrieve`, a retrieval inside `execute_tool`) is one tool call, as
 *    is an LLM span nested in an LLM span, when it is the only child; and the same tool (name,
 *    side; a retrieval matches any name) or LLM call written by two dialects, when the spans are
 *    nested or overlap in time. Per field the dialect with the most information wins
 *    (`dedup-merge.ts`); the evidence of all is kept.
 * 2. One turn per trace. AGENT / `invoke_*` / `agent.turn` spans beat CHAIN: the turn is the
 *    outermost AGENT (a CHAIN that contains an AGENT does not win), else the outermost CHAIN,
 *    earliest first. Another turn candidate of a different dialect with a similar time range
 *    (overlap of at least half of the union) is the same turn seen twice: its fields complete the
 *    turn. A trace with no agent span, tool call, retrieval or LLM call (building an index) has no
 *    turn, and so no tool calls or items. With such activity but no turn span, the turn is
 *    synthesized on the root span of the trace.
 * 3. Turn tokens: the turn span's own usage; when it has none, the sum of the LLM calls under the
 *    turn (a field the turn span has is never added to). The model: the turn span's, else the
 *    first LLM call's.
 * 4. Tool call kind `tool` | `retrieval` | `rerank`. Items belong to the tool call of the span
 *    they were read from; when spans were merged, the best source span gives the documents.
 * 5. Client and server tool calls of one call share a `pair_id`: the same explicit id, else the
 *    same tool name (a retrieval and a plain tool call match, a rerank only a rerank) with
 *    enclosing spans or overlapping time, best match first.
 * 6. A turn without a conversation key takes the one the trace's spans carry (earliest first).
 */
import {
  clusterBySpan,
  clusterInterval,
  mergeCrossDialect,
  mergeNested,
  type Cluster,
} from "./cluster";
import {
  mergeItemSources,
  mergeLlmCalls,
  mergeToolCalls,
  mergeTurns,
} from "./dedup-merge";
import { intervalOf, overlap, SpanIndex, type SpanInfo } from "./trace-index";
import type {
  ContextItemDraft,
  ConversationDraft,
  Entities,
  LlmCallDraft,
  ToolCallDraft,
  TurnDraft,
} from "./types";

/** Entities that depend on one trace and are rebuilt from all its spans. */
export type TraceEntities = Pick<
  Entities,
  "turns" | "toolCalls" | "contextItems"
>;

const NOTHING: TraceEntities = { turns: [], toolCalls: [], contextItems: [] };

/** Share of the union that two turn spans must overlap to be one turn seen twice. */
const SAME_TURN_OVERLAP = 0.5;

const toolInterval = (c: Cluster<ToolCallDraft>) =>
  clusterInterval(c, (d) => intervalOf(d.startedAt, d.endedAt));
const llmInterval = (c: Cluster<LlmCallDraft>) =>
  clusterInterval(c, (d) => intervalOf(d.startedAt, d.endedAt));

/** Tool calls, one per operation, and the final span of every span that was merged into one. */
function mergeTools(
  drafts: readonly ToolCallDraft[],
  index: SpanIndex,
): { calls: ToolCallDraft[]; spanMap: Map<string, string> } {
  const kindOf = (c: Cluster<ToolCallDraft>) =>
    mergeToolCalls(c.drafts, index).kind;
  const nested = mergeNested(
    clusterBySpan(drafts, (d) => d.spanRef),
    index,
    {
      isChild: (c) => kindOf(c) === "retrieval",
      isParent: (c) => kindOf(c) !== "rerank",
    },
  );
  const clusters = mergeCrossDialect(nested, index, {
    buckets: (c) => {
      const m = mergeToolCalls(c.drafts, index);
      if (m.kind === "rerank") return [`rerank|${m.side}`];
      const own = `tool|${m.toolName}|${m.side}`;
      return m.kind === "retrieval" ? [`retrieval|${m.side}`, own] : [own];
    },
    interval: toolInterval,
  });
  const calls = clusters.map((c) => mergeToolCalls(c.drafts, index));
  const spanMap = new Map<string, string>();
  clusters.forEach((c, i) => {
    for (const s of c.spans) spanMap.set(s, calls[i]?.spanRef ?? s);
  });
  return { calls, spanMap };
}

/** LLM calls, one per operation. */
function mergeLlm(
  drafts: readonly LlmCallDraft[],
  index: SpanIndex,
): LlmCallDraft[] {
  const nested = mergeNested(
    clusterBySpan(drafts, (d) => d.spanId),
    index,
    { isChild: () => true, isParent: () => true },
  );
  return mergeCrossDialect(nested, index, {
    buckets: () => ["llm"],
    interval: llmInterval,
  }).map((c) => mergeLlmCalls(c.drafts, index));
}

const turnInterval = (t: TurnDraft) => intervalOf(t.startedAt, t.endedAt);

/** The turn candidate of the trace, with the fields of the same turn from other dialects. */
function chooseTurn(
  candidates: readonly TurnDraft[],
  index: SpanIndex,
): TurnDraft | undefined {
  const merged = clusterBySpan(candidates, (t) => t.rootSpanId).flatMap((c) => {
    const first = c.drafts[0];
    return first === undefined ? [] : [mergeTurns(c.drafts, index, first)];
  });
  const agents = merged.filter((t) => t.kind === "agent");
  const pool = agents.length > 0 ? agents : merged;
  const [root] = pool
    .filter(
      (t) =>
        !pool.some(
          (o) => o !== t && index.isAncestor(o.rootSpanId, t.rootSpanId),
        ),
    )
    .sort(
      (a, b) =>
        (a.startedAt?.getTime() ?? 0) - (b.startedAt?.getTime() ?? 0) ||
        a.rootSpanId.localeCompare(b.rootSpanId),
    );
  if (root === undefined) return undefined;
  const peers = pool
    .filter((o) => o !== root)
    .map((o) => ({ o, near: overlap(turnInterval(root), turnInterval(o)) }))
    .filter((p) => p.near >= SAME_TURN_OVERLAP)
    .sort(
      (a, b) => b.near - a.near || a.o.rootSpanId.localeCompare(b.o.rootSpanId),
    );
  const used = new Set([root.prov.adapter]);
  let turn = root;
  for (const { o } of peers) {
    if (used.has(o.prov.adapter)) continue;
    used.add(o.prov.adapter);
    turn = mergeTurns([turn, o], index, turn);
  }
  return turn;
}

/** Turn on the root span of a trace that has activity but no turn span. */
function synthesizeTurn(
  traceId: string,
  index: SpanIndex,
  activity: readonly { prov: { evidenceSeqs: readonly number[] } }[],
): TurnDraft | undefined {
  const root = index.root();
  if (root === undefined) return undefined;
  const seqs = new Set(activity.flatMap((a) => a.prov.evidenceSeqs));
  return {
    traceId,
    rootSpanId: root.spanId,
    parentSpanId: root.parentSpanId,
    kind: "chain",
    startedAt: root.startedAt,
    endedAt: root.endedAt,
    prov: {
      confidence: "observed",
      method: "trace-root",
      adapter: "dedup",
      adapterVersion: "1",
      evidenceSeqs: [...seqs].sort((x, y) => x - y),
    },
  };
}

/** Tokens and model of the turn from the LLM calls under it, when the turn span has none. */
function withLlmUsage(
  turn: TurnDraft,
  llm: readonly LlmCallDraft[],
  index: SpanIndex,
): TurnDraft {
  const under = llm
    .filter(
      (l) =>
        l.spanId === turn.rootSpanId ||
        index.isAncestor(turn.rootSpanId, l.spanId),
    )
    .sort(
      (a, b) =>
        (a.startedAt?.getTime() ?? 0) - (b.startedAt?.getTime() ?? 0) ||
        a.spanId.localeCompare(b.spanId),
    );
  const sum = (
    get: (l: LlmCallDraft) => number | undefined,
  ): number | undefined => {
    const values = under.flatMap((l) => get(l) ?? []);
    return values.length === 0 ? undefined : values.reduce((a, b) => a + b, 0);
  };
  const tokensIn = turn.tokensIn ?? sum((l) => l.tokensIn);
  const tokensOut = turn.tokensOut ?? sum((l) => l.tokensOut);
  const model = turn.model ?? under.find((l) => l.model !== undefined)?.model;
  const out: TurnDraft = { ...turn };
  if (tokensIn !== undefined) out.tokensIn = tokensIn;
  if (tokensOut !== undefined) out.tokensOut = tokensOut;
  if (model !== undefined) out.model = model;
  return out;
}

/** The conversation key of the earliest conversation draft of the trace. */
function traceConversation(
  conversations: readonly ConversationDraft[],
): string | undefined {
  return [...conversations].sort(
    (a, b) =>
      a.firstSeen.getTime() - b.firstSeen.getTime() ||
      a.conversationKey.localeCompare(b.conversationKey),
  )[0]?.conversationKey;
}

/** Heuristic client/server pairing score of two tool calls of the same name and kind. */
function pairScore(
  client: ToolCallDraft,
  server: ToolCallDraft,
  index: SpanIndex,
): number {
  const near = overlap(
    intervalOf(client.startedAt, client.endedAt),
    intervalOf(server.startedAt, server.endedAt),
  );
  const enclosed =
    index.isAncestor(client.spanRef, server.spanRef) ||
    index.isAncestor(server.spanRef, client.spanRef);
  return enclosed ? 2 + near : near;
}

interface PairCandidate {
  client: ToolCallDraft;
  server: ToolCallDraft;
  score: number;
}

/** Client/server candidates of the calls whose explicit pair id does not already settle them. */
function pairCandidates(
  calls: readonly ToolCallDraft[],
  index: SpanIndex,
): PairCandidate[] {
  const hasSide = (id: string | undefined, side: ToolCallDraft["side"]) =>
    id !== undefined && calls.some((c) => c.pairId === id && c.side === side);
  const open = calls.filter(
    (c) => !(hasSide(c.pairId, "client") && hasSide(c.pairId, "server")),
  );
  const out: PairCandidate[] = [];
  for (const client of open.filter((c) => c.side === "client")) {
    for (const server of open.filter((c) => c.side === "server")) {
      const named =
        client.toolName === server.toolName &&
        (client.kind === "rerank") === (server.kind === "rerank");
      const clash =
        client.pairId !== undefined &&
        server.pairId !== undefined &&
        client.pairId !== server.pairId;
      const score = named && !clash ? pairScore(client, server, index) : 0;
      if (score > 0) out.push({ client, server, score });
    }
  }
  return out.sort(
    (x, y) =>
      y.score - x.score ||
      x.client.spanRef.localeCompare(y.client.spanRef) ||
      x.server.spanRef.localeCompare(y.server.spanRef),
  );
}

/** Gives one `pair_id` to the client and server side of the same call. */
function pairToolCalls(
  calls: readonly ToolCallDraft[],
  index: SpanIndex,
): ToolCallDraft[] {
  const ids = new Map<string, string>();
  for (const { client, server } of pairCandidates(calls, index)) {
    if (ids.has(client.spanRef) || ids.has(server.spanRef)) continue;
    const id = client.pairId ?? server.pairId ?? `span:${client.spanRef}`;
    ids.set(client.spanRef, id);
    ids.set(server.spanRef, id);
  }
  return calls.map((c) => {
    const id = ids.get(c.spanRef);
    return id === undefined ? c : { ...c, pairId: id };
  });
}

/** Items on the final span of their tool call; the best source of each tool call gives the list. */
function remapItems(
  items: readonly ContextItemDraft[],
  spanMap: ReadonlyMap<string, string>,
  index: SpanIndex,
): ContextItemDraft[] {
  const byTool = new Map<string, ContextItemDraft[]>();
  for (const item of items) {
    const tool = spanMap.get(item.toolSpanRef);
    if (tool === undefined) continue;
    byTool.set(tool, [...(byTool.get(tool) ?? []), item]);
  }
  return [...byTool].flatMap(([tool, list]) =>
    mergeItemSources(list, index).map((d) => ({ ...d, toolSpanRef: tool })),
  );
}

/**
 * Unites the drafts of one trace (see the file header). `spans` are all the spans of the trace,
 * also those no adapter described.
 */
export function dedup(
  drafts: readonly Entities[],
  spans: readonly SpanInfo[],
): TraceEntities {
  const index = new SpanIndex(spans);
  const turns = drafts.flatMap((d) => d.turns);
  const active = [
    ...drafts.flatMap((d) => d.toolCalls),
    ...drafts.flatMap((d) => d.llmCalls),
  ];
  const traceId = turns[0]?.traceId ?? active[0]?.traceId;
  if (traceId === undefined) return NOTHING;
  if (!turns.some((t) => t.kind === "agent") && active.length === 0) {
    return NOTHING;
  }
  const { calls, spanMap } = mergeTools(
    drafts.flatMap((d) => d.toolCalls),
    index,
  );
  const chosen =
    chooseTurn(turns, index) ?? synthesizeTurn(traceId, index, active);
  if (chosen === undefined) return NOTHING;
  const turn = withLlmUsage(
    chosen,
    mergeLlm(
      drafts.flatMap((d) => d.llmCalls),
      index,
    ),
    index,
  );
  const conversationKey =
    turn.conversationKey ??
    traceConversation(drafts.flatMap((d) => d.conversations));
  if (conversationKey !== undefined) turn.conversationKey = conversationKey;
  return {
    turns: [turn],
    toolCalls: pairToolCalls(calls, index),
    contextItems: remapItems(
      drafts.flatMap((d) => d.contextItems),
      spanMap,
      index,
    ),
  };
}
