/**
 * Stage `dedup` (M06 T6): unites the drafts that describe the same thing across the spans of ONE
 * trace, and decides the turn of the trace. It is a pure function of the drafts and the span
 * tree, so rebuilding a trace from all its spans always gives the same rows (P6). Aggregate
 * entities (agent, principal, conversation, signal) are not part of this stage: see `aggregate.ts`.
 *
 * Rules:
 * 1. Same operation, many drafts. Drafts of one span (several adapters read it) are one operation.
 *    Then clusters join (`cluster.ts`): a retrieval nested in a tool call or in another retrieval
 *    (LlamaIndex `retrieve` + `_retrieve`, a retrieval inside `execute_tool`; same side) is one
 *    tool call, as is an LLM span nested in an LLM span, when it is the only child and no other
 *    draft describes a span in between; sibling retrievals of one parent call (same side,
 *    overlapping in time by at least 0.8 of their union, under any described ancestor, the turn
 *    root included) that returned exactly the same content hashes, none without a hash, and that
 *    carry the generic name `retrieval` and no pair id (a manual `retrieval` span next to the
 *    retriever span of a framework instrumentation that is parented to its own dispatcher; a
 *    named tool call is never merged this way); and the same tool or LLM call written by two dialects:
 *    tools of the same name and kind (a generic name such as `retrieval` matches a real name only
 *    when one span encloses the other), LLM calls of compatible models (equal, or plus a version suffix). Without an enclosing
 *    span the two must overlap in time by at least 0.8 of their union when their content agrees
 *    (same usage, same documents) and 0.95 when nothing tells them apart, so parallel calls stay
 *    apart. Per field the dialect with the most information wins (`dedup-merge.ts`); the evidence
 *    of all is kept.
 * 2. One turn per trace. AGENT / `invoke_*` / `agent.turn` spans beat CHAIN: the turn is the
 *    outermost AGENT (a CHAIN that contains an AGENT does not win), else the outermost CHAIN,
 *    earliest first. Another turn candidate of a different dialect with a similar time range
 *    (overlap of at least half of the union; also a CHAIN, agent precedence only picks the turn
 *    span) is the same turn seen twice: its fields complete the
 *    turn, except a candidate below the turn (a sub-agent), which lends no usage, name, model or
 *    status. A trace with no agent span, tool call, retrieval or LLM call (building an index) has
 *    no turn, and so no tool calls or items. With such activity but no turn span, the turn is
 *    synthesized on the earliest span of the trace without a parent (ties by span id).
 * 3. Turn tokens: the turn span's own usage; when it has none, the sum of the LLM calls under the
 *    turn (a field the turn span has is never added to); an LLM call that has LLM calls below it
 *    (router, fallback, retry; no tool or turn span in between) is not counted, only the calls below. For a synthesized turn, all the LLM
 *    calls of the trace. The model: the turn span's, else the first LLM call's. The evidence of
 *    the calls the values come from is added to the turn.
 * 4. Tool call kind `tool` | `retrieval` | `rerank`. Items belong to the tool call of the span
 *    they were read from; when spans were merged, the best source span gives the documents.
 * 5. Client and server tool calls of one call share a `pair_id`: the same explicit id, else the
 *    same tool name (a retrieval and a plain tool call match, a rerank only a rerank) with
 *    enclosing spans or overlapping time, best match first.
 * 6. A turn without a conversation key takes the one the trace's spans carry (earliest first).
 *    The turn also takes the user the trace names (`user.id`, smallest `userRef`), for S2.
 * 7. Operations (HTTP, database and MCP calls) are united and tied to their tool call, turn or
 *    nothing by `operations.ts`; they never create a turn.
 * 8. Steps (ADR-019 rule 14, 7-2b). Every step (`ctxflow.step.name`, `ingest.*`, `data.write`...)
 *    creates a scope and a span or operation takes the nearest step as `step_span_ref`. A scope with
 *    no agent of its own is transparent: its LLM calls, tool calls, items and operations belong to the
 *    scope around it, and with no turn around it the trace goes through rules 1-7 as without steps
 *    (so a trace with no step is unchanged, a chat with a pipeline keeps its turn and tokens, and a
 *    synthesized turn stays). A scope with an agent of its own gives one turn per agent that has no
 *    agent above it (the others fold as in rule 2; no conversation, the step span), and the turn
 *    around excludes that subtree: tools, items, operations and tokens. The tool and turn of an
 *    operation are found going up to the first agent scope, crossing transparent ones. A candidate
 *    completes at most one turn, and one that wraps several turns lends nothing.
 */
import {
  clusterBySpan,
  enclosingPairs,
  iou,
  mergeCrossDialect,
  mergeNested,
  mergeSiblings,
  overlappingPairs,
  type Agreement,
  type Cluster,
} from "./cluster";
import {
  GENERIC_TOOL_NAMES,
  mergeItemSources,
  mergeLlmCalls,
  mergeToolCalls,
  mergeTurns,
} from "./dedup-merge";
import { unionSeqs } from "./evidence";
import { RETRIEVAL_SPAN } from "../semconv/generated";
import {
  hull,
  intervalOf,
  overlap,
  type Interval,
  SpanIndex,
  type SpanInfo,
} from "./trace-index";
import { resolveOperations, withToolAccess } from "./operations";
import { stepScopeOf, type ScopeOf } from "./step-scope";
import { pickServerName } from "../trace/values";
import { UNNAMED_TOOL } from "../../shared/agent-read";
import {
  emptyEntities,
  type ContextItemDraft,
  type ConversationDraft,
  type PrincipalDraft,
  type Entities,
  type LlmCallDraft,
  type RecordWriteLink,
  type ResolvedOperation,
  type ToolCallDraft,
  type TurnDraft,
} from "../trace/types";

/** Entities that depend on one trace and are rebuilt from all its spans. */
export type TraceEntities = Pick<
  Entities,
  "turns" | "toolCalls" | "contextItems"
> & { operations: ResolvedOperation[]; recordWrites: RecordWriteLink[] };

/** The turn, tool calls and items of a trace, before its operations. */
type TurnEntities = Omit<TraceEntities, "operations" | "recordWrites">;

const NOTHING: TurnEntities = { turns: [], toolCalls: [], contextItems: [] };

/** Share of the union that two turn spans must overlap to be one turn seen twice. */
const SAME_TURN_OVERLAP = 0.5;

/** Memoizes a function of one cluster, so a merge is computed once per cluster. */
function memoize<K extends object, V>(fn: (key: K) => V): (key: K) => V {
  const known = new Map<K, V>();
  return (key) => {
    const hit = known.get(key);
    if (hit !== undefined) return hit;
    const value = fn(key);
    known.set(key, value);
    return value;
  };
}

interface ToolFacts {
  call: ToolCallDraft;
  /** Sorted document refs of the cluster, joined; empty when no document was read. */
  docs: string;
}

/** Same side, tool or retrieval (a tool that wraps a retriever is one call either way; rerank only matches rerank); the name must match, or be generic when one span encloses the other. */
function agreeTools(a: ToolFacts, b: ToolFacts, related: boolean): Agreement {
  const [x, y] = [a.call, b.call];
  if (x.side !== y.side || (x.kind === "rerank") !== (y.kind === "rerank"))
    return undefined;
  if (x.toolName !== y.toolName) {
    const generic =
      GENERIC_TOOL_NAMES.has(x.toolName) || GENERIC_TOOL_NAMES.has(y.toolName);
    if (!related || !generic) return undefined;
  }
  if (!related && a.docs !== "" && b.docs !== "") {
    return a.docs === b.docs ? "evidence" : "weak";
  }
  return "neutral";
}

/**
 * A draft whose side is only a default (`sideInferred`: a retrieval span that names no side) takes
 * the side of the nearest ancestor span that is a tool call; with none it keeps the default. The
 * side of an ancestor is the one `mergeToolCalls` gives (the same precedence for every draft
 * order), so two dialects on the ancestor do not make the result depend on arrival order.
 */
function resolveSides(
  drafts: readonly ToolCallDraft[],
  index: SpanIndex,
): ToolCallDraft[] {
  const bySpan = new Map<string, ToolCallDraft[]>();
  for (const d of drafts) {
    if (d.sideInferred === true) continue;
    const list = bySpan.get(d.spanRef) ?? [];
    list.push(d);
    bySpan.set(d.spanRef, list);
  }
  const sideOfSpan = new Map<string, "client" | "server">();
  for (const [spanRef, list] of bySpan) {
    sideOfSpan.set(spanRef, mergeToolCalls(list, index).side);
  }
  return drafts.map((d) => {
    if (d.sideInferred !== true) return d;
    const parent = index.findAncestor(d.spanRef, (a) => sideOfSpan.has(a));
    const side = parent === undefined ? undefined : sideOfSpan.get(parent);
    return side === undefined ? d : { ...d, side };
  });
}

/**
 * The hashes of a retrieval's items as one sorted key, with the side; undefined when it has no
 * items or one item has no content hash (nothing to tell two retrievals apart by).
 */
function hashSignature(
  hashes: readonly (string | undefined)[],
  side: string,
): string | undefined {
  const known = hashes.flatMap((h) => h ?? []);
  if (known.length === 0 || known.length !== hashes.length) return undefined;
  return `${side}\u0000${known.sort().join("\n")}`;
}

/** Tool calls, one per operation, and the final span of every span that was merged into one. */
function mergeTools(
  rawDrafts: readonly ToolCallDraft[],
  items: readonly ContextItemDraft[],
  index: SpanIndex,
  described: ReadonlySet<string>,
): {
  calls: ToolCallDraft[];
  spanMap: Map<string, string>;
  twins: Map<string, string>;
} {
  const drafts = resolveSides(rawDrafts, index);
  const merged = memoize((c: Cluster<ToolCallDraft>) =>
    mergeToolCalls(c.drafts, index),
  );
  const refsBySpan = new Map<string, string[]>();
  for (const item of items) {
    const list = refsBySpan.get(item.toolSpanRef) ?? [];
    list.push(item.itemRef);
    refsBySpan.set(item.toolSpanRef, list);
  }
  // Hash of each item read from each span, once per (span, rank): a span that two adapters
  // describe lists every item twice. The sibling rule compares what a retrieval returned.
  const hashesBySpan = new Map<string, Map<number, string | undefined>>();
  for (const item of items) {
    const ranks = hashesBySpan.get(item.toolSpanRef) ?? new Map();
    ranks.set(item.rank, ranks.get(item.rank) ?? item.contentHash);
    hashesBySpan.set(item.toolSpanRef, ranks);
  }
  const siblings = mergeSiblings(
    clusterBySpan(drafts, (d) => d.spanRef),
    index,
    {
      // Only the generic retriever span (`retrieval`) of a framework or SDK: a named tool call or
      // one with a pair / tool call id is its own call, whatever it returned.
      key: (c) => {
        const call = merged(c);
        return call.kind === "retrieval" &&
          call.toolName === RETRIEVAL_SPAN &&
          call.pairId === undefined
          ? hashSignature(
              c.spans.flatMap((s) => [
                ...(hashesBySpan.get(s)?.values() ?? []),
              ]),
              call.side,
            )
          : undefined;
      },
      interval: (c) => hull(c.spans.map((s) => index.interval(s))),
    },
    described,
  );
  // Spans joined as siblings: their item lists are one list seen twice (see `mergeItemSources`).
  const twins = new Map<string, string>();
  for (const c of siblings) {
    if (c.spans.length > 1)
      for (const sp of c.spans) twins.set(sp, c.spans[0] ?? sp);
  }
  const nested = mergeNested(
    siblings,
    index,
    {
      // A retrieval in a tool call, or a plain tool call in a tool call of the same name (an agent
      // framework's `execute_tool X` around the MCP client span `MCP send tools/call X`).
      isChild: (c) => merged(c).kind !== "rerank",
      isParent: (c) => merged(c).kind !== "rerank",
      fits: (child, parent) => {
        const [x, y] = [merged(child), merged(parent)];
        if (x.side !== y.side) return false;
        if (x.kind === "retrieval") return true;
        // Two tools with no name are not "the same tool": never fold them together (R5).
        return (
          y.kind === "tool" &&
          x.toolName === y.toolName &&
          x.toolName !== UNNAMED_TOOL
        );
      },
    },
    described,
  );
  const clusters = mergeCrossDialect(nested, index, {
    facts: (c): ToolFacts => ({
      call: merged(c),
      docs: [...new Set(c.spans.flatMap((s) => refsBySpan.get(s) ?? []))]
        .sort()
        .join("\n"),
    }),
    overlapKey: ({ call }) =>
      call.kind === "rerank"
        ? `rerank|${call.side}`
        : `call|${call.toolName}|${call.side}`,
    relatedKey: ({ call }) =>
      `${call.kind === "rerank" ? "rerank" : "call"}|${call.side}`,
    agree: agreeTools,
    spanOf: (d) => d.spanRef,
    draftInterval: (d) => intervalOf(d.startedAt, d.endedAt),
  });
  // A server call's pair id is the one its client twin must keep: when nested client spans carry
  // different ids (the wrapper's `gen_ai.tool.call.id`, the MCP `session:rpc`), the shared one wins.
  const serverIds = new Set(
    drafts.flatMap((d) =>
      d.side === "server" && d.pairId !== undefined ? [d.pairId] : [],
    ),
  );
  const calls = clusters.map((c) => {
    const call = mergeToolCalls(c.drafts, index);
    if (call.side !== "client" || call.pairId === undefined) return call;
    if (serverIds.has(call.pairId)) return call;
    const shared = c.drafts.find(
      (d) => d.pairId !== undefined && serverIds.has(d.pairId),
    );
    return shared?.pairId === undefined
      ? call
      : { ...call, pairId: shared.pairId };
  });
  const spanMap = new Map<string, string>();
  clusters.forEach((c, i) => {
    for (const s of c.spans) spanMap.set(s, calls[i]?.spanRef ?? s);
  });
  return { calls, spanMap, twins };
}

/** What a model name may add to be the same model: a date, a four digit revision, `@tag` or `-latest`. */
const VERSION_SUFFIX = /^(?:-\d{4}(?:-\d{2}-\d{2})?|-\d{8}|@\S+|-latest)$/;

/**
 * Model names that can be one model: equal (any case), or one is the other plus a version suffix
 * (`gpt-4o` and `gpt-4o-2024-08-06`; not `gpt-4` and `gpt-4o`).
 */
function sameModel(a: string, b: string): boolean {
  const [x, y] = [a.toLowerCase(), b.toLowerCase()];
  const [short, long] = x.length <= y.length ? [x, y] : [y, x];
  return (
    short === long ||
    (long.startsWith(short) && VERSION_SUFFIX.test(long.slice(short.length)))
  );
}

/** Share of the larger count that two token counts of one call may differ by (cache tokens). */
const TOKEN_SLACK = 0.05;

/** Two LLM calls can be one call: compatible models; unless enclosed, close usage when both give it. */
function agreeLlm(
  x: LlmCallDraft,
  y: LlmCallDraft,
  related: boolean,
): Agreement {
  if (x.model !== undefined && y.model !== undefined) {
    if (!sameModel(x.model, y.model)) return undefined;
  }
  if (related) return "neutral";
  const pairs = [
    { a: x.tokensIn, b: y.tokensIn },
    { a: x.tokensOut, b: y.tokensOut },
  ].flatMap(({ a, b }) => (a === undefined || b === undefined ? [] : [[a, b]]));
  const close = (a: number, b: number) =>
    Math.abs(a - b) <= TOKEN_SLACK * Math.max(a, b);
  if (pairs.every(([a, b]) => a === b)) {
    return pairs.length > 0 ? "evidence" : "neutral";
  }
  const outputEqual = x.tokensOut !== undefined && x.tokensOut === y.tokensOut;
  return pairs.every(([a, b]) => close(a ?? 0, b ?? 0)) || outputEqual
    ? "neutral"
    : undefined;
}

/** LLM calls, one per operation. */
function mergeLlm(
  drafts: readonly LlmCallDraft[],
  index: SpanIndex,
  described: ReadonlySet<string>,
): Cluster<LlmCallDraft>[] {
  const nested = mergeNested(
    clusterBySpan(drafts, (d) => d.spanId),
    index,
    { isChild: () => true, isParent: () => true, fits: () => true },
    described,
  );
  return mergeCrossDialect(nested, index, {
    facts: (c) => mergeLlmCalls(c.drafts, index),
    overlapKey: () => "llm",
    relatedKey: () => "llm",
    agree: agreeLlm,
    spanOf: (d) => d.spanId,
    draftInterval: (d) => intervalOf(d.startedAt, d.endedAt),
  });
}

const turnInterval = (t: TurnDraft) => intervalOf(t.startedAt, t.endedAt);

/** A turn that is a sub-agent of the main turn lends only what is not its own: no usage, name, model or status. */
function asSubAgent(peer: TurnDraft): TurnDraft {
  const out: TurnDraft = { ...peer };
  delete out.tokensIn;
  delete out.tokensOut;
  delete out.serviceName;
  delete out.model;
  delete out.status;
  return out;
}

/** The turn candidates, one per span, with the fields every dialect wrote of it. */
function mergeCandidates(
  candidates: readonly TurnDraft[],
  index: SpanIndex,
): TurnDraft[] {
  return clusterBySpan(candidates, (t) => t.rootSpanId).flatMap((c) => {
    const first = c.drafts[0];
    return first === undefined ? [] : [mergeTurns(c.drafts, index, first)];
  });
}

/**
 * The turn of `root` with the fields of the same turn from other dialects: a candidate of another
 * adapter that overlaps it by at least half of the union, one below it only as a sub-agent. Also the
 * spans of the candidates it took (`members`, the root first).
 */
function completeTurn(
  root: TurnDraft,
  others: readonly TurnDraft[],
  index: SpanIndex,
): { turn: TurnDraft; members: string[] } {
  const peers = others
    .map((o) => ({ o, near: overlap(turnInterval(root), turnInterval(o)) }))
    .filter((p) => p.near >= SAME_TURN_OVERLAP)
    .sort(
      (a, b) => b.near - a.near || a.o.rootSpanId.localeCompare(b.o.rootSpanId),
    );
  const used = new Set([root.prov.adapter]);
  const members = [root.rootSpanId];
  let turn = root;
  for (const { o } of peers) {
    if (used.has(o.prov.adapter)) continue;
    used.add(o.prov.adapter);
    members.push(o.rootSpanId);
    const sub = index.isAncestor(root.rootSpanId, o.rootSpanId);
    turn = mergeTurns([turn, sub ? asSubAgent(o) : o], index, turn);
  }
  return { turn, members };
}

/** The turn candidate of the trace, with the fields of the same turn from other dialects. */
function chooseTurn(
  candidates: readonly TurnDraft[],
  index: SpanIndex,
): TurnDraft | undefined {
  const merged = mergeCandidates(candidates, index);
  const agents = merged.filter((t) => t.kind === "agent");
  const pool = agents.length > 0 ? agents : merged;
  const inPool = new Set(pool.map((t) => t.rootSpanId));
  const startOf = (t: TurnDraft): number =>
    index.interval(t.rootSpanId)?.start ?? turnInterval(t)?.start ?? 0;
  const [root] = pool
    .filter(
      (t) =>
        index.findAncestor(t.rootSpanId, (a) => inPool.has(a)) === undefined,
    )
    .sort(
      (a, b) =>
        startOf(a) - startOf(b) || a.rootSpanId.localeCompare(b.rootSpanId),
    );
  if (root === undefined) return undefined;
  return completeTurn(
    root,
    merged.filter((o) => o !== root),
    index,
  ).turn;
}

/**
 * Turn on the root span of a trace that has activity but no turn span: the earliest span without a
 * parent in the trace (ties by span id).
 */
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

/**
 * The LLM calls that have no LLM call below them without a tool or turn span in between: a
 * router, fallback or retry span that wraps the calls it made is not a call of its own, so its
 * usage is never added on top of theirs. An LLM call that runs inside a tool of another call
 * (a sub-agent tool) is counted next to it.
 */
function leafCalls(
  clusters: readonly Cluster<LlmCallDraft>[],
  index: SpanIndex,
  described: ReadonlySet<string>,
): LlmCallDraft[] {
  const owner = new Map<string, number>();
  clusters.forEach((c, i) => c.spans.forEach((s) => owner.set(s, i)));
  const wrapping = new Set<number>();
  clusters.forEach((c, i) => {
    for (const span of c.spans) {
      index.findAncestor(span, (anc) => {
        const o = owner.get(anc);
        // A tool or turn span in between: the inner call belongs to its work, not to a wrapper.
        if (o === undefined) return described.has(anc);
        if (o === i) return false;
        // An ancestor already marked was walked up from before: the rest is marked too.
        if (wrapping.has(o)) return true;
        wrapping.add(o);
        return false;
      });
    }
  });
  return clusters.flatMap((c, i) =>
    wrapping.has(i) ? [] : [mergeLlmCalls(c.drafts, index)],
  );
}

/**
 * Tokens and model of the turn from the LLM calls, when the turn span has none: the calls under
 * the turn span, or all the calls of the trace for a synthesized turn (`whole`). The evidence of
 * the calls it took the values from is added to the turn.
 */
function withLlmUsage(
  turn: TurnDraft,
  llm: readonly LlmCallDraft[],
  index: SpanIndex,
  whole: boolean,
): TurnDraft {
  const under = llm
    .filter(
      (l) =>
        whole ||
        l.spanId === turn.rootSpanId ||
        index.isAncestor(turn.rootSpanId, l.spanId),
    )
    .sort(
      (a, b) =>
        (index.interval(a.spanId)?.start ?? 0) -
          (index.interval(b.spanId)?.start ?? 0) ||
        a.spanId.localeCompare(b.spanId),
    );
  const used = new Set<LlmCallDraft>();
  const sum = (
    own: number | undefined,
    get: (l: LlmCallDraft) => number | undefined,
  ): number | undefined => {
    if (own !== undefined) return own;
    const from = under.filter((l) => get(l) !== undefined);
    from.forEach((l) => used.add(l));
    return from.length === 0
      ? undefined
      : from.reduce((acc, l) => acc + (get(l) ?? 0), 0);
  };
  const tokensIn = sum(turn.tokensIn, (l) => l.tokensIn);
  const tokensOut = sum(turn.tokensOut, (l) => l.tokensOut);
  const first =
    turn.model === undefined
      ? under.find((l) => l.model !== undefined)
      : undefined;
  if (first !== undefined) used.add(first);
  const out: TurnDraft = { ...turn };
  if (tokensIn !== undefined) out.tokensIn = tokensIn;
  if (tokensOut !== undefined) out.tokensOut = tokensOut;
  if (first?.model !== undefined) out.model = first.model;
  out.prov = {
    ...turn.prov,
    evidenceSeqs: unionSeqs(
      turn.prov.evidenceSeqs,
      [...used].flatMap((l) => l.prov.evidenceSeqs),
    ),
  };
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

/** The user of the trace: the smallest `userRef` of its principal drafts (stable across rebuilds). */
function traceUser(principals: readonly PrincipalDraft[]): string | undefined {
  return principals.map((p) => p.userRef).sort()[0];
}

interface PairCandidate {
  client: ToolCallDraft;
  server: ToolCallDraft;
  score: number;
}

const callInterval = (
  c: ToolCallDraft,
  index: SpanIndex,
): Interval | undefined =>
  index.interval(c.spanRef) ?? intervalOf(c.startedAt, c.endedAt);

/** Candidate of a client and a server call; undefined for two sides of one kind or two pair ids that clash. */
function pairOf(
  x: ToolCallDraft,
  y: ToolCallDraft,
  enclosed: boolean,
  index: SpanIndex,
): PairCandidate | undefined {
  if (x.side === y.side) return undefined;
  const [client, server] = x.side === "client" ? [x, y] : [y, x];
  if (
    client.pairId !== undefined &&
    server.pairId !== undefined &&
    client.pairId !== server.pairId
  )
    return undefined;
  const [ci, si] = [callInterval(client, index), callInterval(server, index)];
  const near =
    ci === undefined || si === undefined
      ? 0
      : Math.max(iou(ci, si), Number.EPSILON);
  return { client, server, score: enclosed ? 2 + near : near };
}

/** Candidates among the calls of one name: enclosing spans, or intervals that touch. */
function groupCandidates(
  group: readonly ToolCallDraft[],
  index: SpanIndex,
): PairCandidate[] {
  const nodes = group.map((c) => ({
    spans: [c.spanRef],
    interval: callInterval(c, index),
  }));
  const pairs = [
    ...enclosingPairs(nodes, index).map(([p, q]) => [p, q, true] as const),
    ...overlappingPairs(nodes, (i) =>
      group[i]?.side === "client" ? 0 : 1,
    ).map(([p, q]) => [p, q, false] as const),
  ];
  const seen = new Set<string>();
  return pairs.flatMap(([p, q, enclosed]) => {
    const key = `${Math.min(p, q)}|${Math.max(p, q)}`;
    const [x, y] = [group[p], group[q]];
    if (seen.has(key) || x === undefined || y === undefined) return [];
    seen.add(key);
    return pairOf(x, y, enclosed, index) ?? [];
  });
}

/**
 * Candidates of a call with a generic name (`unknown`: an MCP client span named only
 * `MCP send tools/call`) and a differently named call of the other side, only when one span
 * encloses the other (the rule of `agreeTools`). They rank below the pairs of one name.
 */
function genericCandidates(
  calls: readonly ToolCallDraft[],
  index: SpanIndex,
): PairCandidate[] {
  const pool = calls.filter((c) => c.kind !== "rerank");
  const nodes = pool.map((c) => ({
    spans: [c.spanRef],
    interval: callInterval(c, index),
  }));
  return enclosingPairs(nodes, index).flatMap(([p, q]) => {
    const [x, y] = [pool[p], pool[q]];
    if (x === undefined || y === undefined || x.toolName === y.toolName)
      return [];
    if (
      !GENERIC_TOOL_NAMES.has(x.toolName) &&
      !GENERIC_TOOL_NAMES.has(y.toolName)
    )
      return [];
    const pair = pairOf(x, y, true, index);
    return pair === undefined
      ? []
      : [{ ...pair, score: 1 + (pair.score - 2) / 2 }];
  });
}

/** Client/server candidates of the calls whose explicit pair id does not already settle them. */
function pairCandidates(
  calls: readonly ToolCallDraft[],
  index: SpanIndex,
): PairCandidate[] {
  const sides = new Map<string, { client: boolean; server: boolean }>();
  for (const c of calls) {
    if (c.pairId === undefined) continue;
    const has = sides.get(c.pairId) ?? { client: false, server: false };
    has[c.side] = true;
    sides.set(c.pairId, has);
  }
  const groups = new Map<string, ToolCallDraft[]>();
  for (const c of calls) {
    const has = c.pairId === undefined ? undefined : sides.get(c.pairId);
    if (has?.client === true && has.server === true) continue;
    const key = `${c.kind === "rerank" ? "rerank" : "call"}|${c.toolName}`;
    const list = groups.get(key);
    if (list === undefined) groups.set(key, [c]);
    else list.push(c);
  }
  const open = [...groups.values()].flat();
  return [
    ...[...groups.values()].flatMap((g) => groupCandidates(g, index)),
    ...genericCandidates(open, index),
  ].sort(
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
  // One call seen from both sides names one server: the server span's `service.name`, else the
  // client address (D19).
  // A call that already carries an explicit pair id (one that `pairCandidates` leaves alone) is paired too.
  const pairOf = (c: ToolCallDraft): string | undefined =>
    ids.get(c.spanRef) ?? c.pairId;
  const namesByPair = new Map<string, { server: string[]; client: string[] }>();
  for (const c of calls) {
    const id = pairOf(c);
    if (id === undefined || c.serverName === undefined) continue;
    const names = namesByPair.get(id) ?? { server: [], client: [] };
    names[c.side].push(c.serverName);
    namesByPair.set(id, names);
  }
  const serverByPair = new Map<string, string>();
  for (const [id, names] of namesByPair) {
    const named = pickServerName([...names.server, ...names.client]);
    if (named !== undefined) serverByPair.set(id, named);
  }
  return calls.map((c) => {
    const id = pairOf(c);
    if (id === undefined) return c;
    const serverName = serverByPair.get(id);
    return {
      ...c,
      pairId: id,
      ...(serverName === undefined ? {} : { serverName }),
    };
  });
}

/** Items on the final span of their tool call; the best source of each tool call gives the list. */
function remapItems(
  items: readonly ContextItemDraft[],
  spanMap: ReadonlyMap<string, string>,
  index: SpanIndex,
  twins: ReadonlyMap<string, string>,
): ContextItemDraft[] {
  const byTool = new Map<string, ContextItemDraft[]>();
  for (const item of items) {
    const tool = spanMap.get(item.toolSpanRef);
    if (tool === undefined) continue;
    const list = byTool.get(tool);
    if (list === undefined) byTool.set(tool, [item]);
    else list.push(item);
  }
  return [...byTool].flatMap(([tool, list]) =>
    mergeItemSources(list, index, twins).map((d) => ({
      ...d,
      toolSpanRef: tool,
    })),
  );
}

/**
 * A client and a server call that are paired are one real call, so its items live once: on the
 * server call when it has them, else on the client call. A client item is dropped when the paired
 * server call has an item with the same `(item_ref, rank)`.
 */
function dedupPairItems(
  calls: readonly ToolCallDraft[],
  items: readonly ContextItemDraft[],
): ContextItemDraft[] {
  const serverKeys = new Map<string, Set<string>>();
  const pairOfSpan = new Map<string, string>();
  for (const c of calls) {
    if (c.pairId !== undefined) pairOfSpan.set(c.spanRef, c.pairId);
  }
  const key = (i: ContextItemDraft) => `${i.itemRef}\u0000${i.rank}`;
  for (const c of calls) {
    if (c.side !== "server" || c.pairId === undefined) continue;
    const keys = serverKeys.get(c.pairId) ?? new Set<string>();
    for (const i of items) if (i.toolSpanRef === c.spanRef) keys.add(key(i));
    serverKeys.set(c.pairId, keys);
  }
  const sideOfSpan = new Map(calls.map((c) => [c.spanRef, c.side]));
  return items.filter((i) => {
    if (sideOfSpan.get(i.toolSpanRef) !== "client") return true;
    const pair = pairOfSpan.get(i.toolSpanRef);
    return pair === undefined || !serverKeys.get(pair)?.has(key(i));
  });
}

/** The turn without aggregate usage: it is then summed from its own LLM calls (`withLlmUsage`). */
function withoutUsage(turn: TurnDraft): TurnDraft {
  const rest = { ...turn };
  delete rest.tokensIn;
  delete rest.tokensOut;
  return rest;
}

/**
 * Turn, tool calls and items of one trace, and the final span of every span merged into a tool
 * call (empty when the trace has no turn). `ownsStepTurn` tells a turn root that contains the turn
 * of a step below it: its usage is only its own calls, never an aggregate that includes the step's.
 */
function dedupTurn(
  drafts: readonly Entities[],
  index: SpanIndex,
  ownsStepTurn?: (rootSpanId: string) => boolean,
): TurnEntities & { spanMap: ReadonlyMap<string, string> } {
  const none = { ...NOTHING, spanMap: new Map<string, string>() };
  const turns = drafts.flatMap((d) => d.turns);
  const active = [
    ...drafts.flatMap((d) => d.toolCalls),
    ...drafts.flatMap((d) => d.llmCalls),
  ];
  const traceId = turns[0]?.traceId ?? active[0]?.traceId;
  if (traceId === undefined) return none;
  if (!turns.some((t) => t.kind === "agent") && active.length === 0) {
    return none;
  }
  const toolDrafts = drafts.flatMap((d) => d.toolCalls);
  const llmDrafts = drafts.flatMap((d) => d.llmCalls);
  const items = drafts.flatMap((d) => d.contextItems);
  const described = new Set<string>([
    ...turns.map((t) => t.rootSpanId),
    ...toolDrafts.map((t) => t.spanRef),
    ...llmDrafts.map((l) => l.spanId),
  ]);
  const { calls, spanMap, twins } = mergeTools(
    toolDrafts,
    items,
    index,
    described,
  );
  const candidate = chooseTurn(turns, index);
  const owning =
    candidate !== undefined && ownsStepTurn?.(candidate.rootSpanId) === true;
  const kept = owning ? withoutUsage(candidate) : candidate;
  const chosen = kept ?? synthesizeTurn(traceId, index, active);
  if (chosen === undefined) return none;
  const turn = withLlmUsage(
    chosen,
    leafCalls(mergeLlm(llmDrafts, index, described), index, described),
    index,
    candidate === undefined,
  );
  const conversationKey =
    turn.conversationKey ??
    traceConversation(drafts.flatMap((d) => d.conversations));
  if (conversationKey !== undefined) turn.conversationKey = conversationKey;
  const userRef = traceUser(drafts.flatMap((d) => d.principals));
  if (userRef !== undefined) turn.userRef = userRef;
  const paired = pairToolCalls(calls, index);
  // The only turn of the trace owns every tool call and item.
  const turnSpanRef = turn.rootSpanId;
  return {
    turns: [turn],
    toolCalls: paired.map((c) => ({ ...c, turnSpanRef })),
    contextItems: dedupPairItems(
      paired,
      remapItems(items, spanMap, index, twins),
    ).map((i) => ({ ...i, turnSpanRef })),
    spanMap,
  };
}

/**
 * The candidates each root of a step scope may complete; a candidate goes to at most one root. One
 * under a root belongs to it. One above roots belongs to the only root below it, and lends nothing
 * when it wraps several (a `CHAIN` around sibling agents has no usage of their own). One that is a
 * peer (no root above or below) goes to the root it overlaps most.
 */
function lendCandidates(
  merged: readonly TurnDraft[],
  roots: readonly TurnDraft[],
  rootIds: ReadonlySet<string>,
  index: SpanIndex,
): Map<string, TurnDraft[]> {
  const out = new Map<string, TurnDraft[]>();
  const give = (root: string, o: TurnDraft): void => {
    out.set(root, [...(out.get(root) ?? []), o]);
  };
  for (const o of merged) {
    if (rootIds.has(o.rootSpanId)) continue;
    const above = index.findAncestor(o.rootSpanId, (a) => rootIds.has(a));
    if (above !== undefined) {
      give(above, o);
      continue;
    }
    const below = roots.filter((r) =>
      index.isAncestor(o.rootSpanId, r.rootSpanId),
    );
    if (below.length > 1) continue;
    const [only] = below;
    if (only !== undefined) {
      give(only.rootSpanId, o);
      continue;
    }
    const [best] = roots
      .map((r) => ({ r, near: overlap(turnInterval(r), turnInterval(o)) }))
      .filter((p) => p.near >= SAME_TURN_OVERLAP)
      .sort((a, b) => b.near - a.near);
    if (best !== undefined) give(best.r.rootSpanId, o);
  }
  return out;
}

/** The turns of one step scope: the same entities as a trace, and who owns which span. */
interface ScopeEntities extends TurnEntities {
  spanMap: ReadonlyMap<string, string>;
  /** Span of each turn candidate that is (a view of) a turn, to the root span of its turn. */
  owners: ReadonlyMap<string, string>;
}

/**
 * Turns, tool calls and items inside one step (ADR-019 rule 14, 7-2b): each agent that has no agent
 * above it in the scope is the root of a turn (`chooseTurn` per root: the same agent seen by another
 * dialect is the same turn, one below it a sub-agent). A `CHAIN` makes no turn here and nothing is
 * synthesized: activity outside an agent has no turn and its tool calls and items are not stored.
 * A tool call, item and LLM call belong to the turn whose root is their nearest ancestor. A turn of a
 * step has no conversation and carries the step span.
 */
function dedupStep(
  drafts: Entities,
  index: SpanIndex,
  stepSpan: string,
  userRef: string | undefined,
  ownsStepTurn: (rootSpanId: string) => boolean,
): ScopeEntities | undefined {
  const turns = drafts.turns;
  if (!turns.some((t) => t.kind === "agent")) return undefined;
  const described = new Set<string>([
    ...turns.map((t) => t.rootSpanId),
    ...drafts.toolCalls.map((t) => t.spanRef),
    ...drafts.llmCalls.map((l) => l.spanId),
  ]);
  const { calls, spanMap, twins } = mergeTools(
    drafts.toolCalls,
    drafts.contextItems,
    index,
    described,
  );
  const merged = mergeCandidates(turns, index);
  const agents = merged.filter((t) => t.kind === "agent");
  const inPool = new Set(agents.map((t) => t.rootSpanId));
  const roots = agents.filter(
    (t) => index.findAncestor(t.rootSpanId, (a) => inPool.has(a)) === undefined,
  );
  const rootIds = new Set(roots.map((t) => t.rootSpanId));
  const startOf = (t: TurnDraft): number =>
    index.interval(t.rootSpanId)?.start ?? turnInterval(t)?.start ?? 0;
  roots.sort(
    (a, b) =>
      startOf(a) - startOf(b) || a.rootSpanId.localeCompare(b.rootSpanId),
  );
  const lent = lendCandidates(merged, roots, rootIds, index);
  const completed = roots.map((root) => {
    const done = completeTurn(root, lent.get(root.rootSpanId) ?? [], index);
    return ownsStepTurn(done.turn.rootSpanId)
      ? { ...done, turn: withoutUsage(done.turn) }
      : done;
  });
  const owners = new Map<string, string>();
  for (const { turn, members } of completed) {
    for (const m of members) owners.set(m, turn.rootSpanId);
  }
  const ownerOf = (span: string): string | undefined => {
    const hit = owners.has(span)
      ? span
      : index.findAncestor(span, (a) => owners.has(a));
    return hit === undefined ? undefined : owners.get(hit);
  };
  const leaves = leafCalls(
    mergeLlm(drafts.llmCalls, index, described),
    index,
    described,
  );
  const outTurns = completed.map(({ turn }) => {
    const mine = leaves.filter((l) => ownerOf(l.spanId) === turn.rootSpanId);
    const out = withLlmUsage(turn, mine, index, false);
    delete out.conversationKey;
    out.stepSpanRef = stepSpan;
    if (userRef !== undefined) out.userRef = userRef;
    return out;
  });
  const paired = pairToolCalls(calls, index);
  const owned = paired.flatMap((c) => {
    const turnSpanRef = ownerOf(c.spanRef);
    return turnSpanRef === undefined ? [] : [{ ...c, turnSpanRef }];
  });
  const items = dedupPairItems(
    paired,
    remapItems(drafts.contextItems, spanMap, index, twins),
  ).flatMap((i) => {
    const turnSpanRef = ownerOf(i.toolSpanRef);
    return turnSpanRef === undefined ? [] : [{ ...i, turnSpanRef }];
  });
  const keptSpans = new Set(owned.map((c) => c.spanRef));
  return {
    turns: outTurns,
    toolCalls: owned,
    contextItems: items,
    spanMap: new Map([...spanMap].filter(([, final]) => keptSpans.has(final))),
    owners,
  };
}

/**
 * The `data.write` spans of the trace, each with the tool call it ran in: the nearest ancestor
 * span that is (or was merged into) a tool call. With no turn there is no tool call.
 */
function linkRecordWrites(
  drafts: readonly Entities[],
  index: SpanIndex,
  spanMap: ReadonlyMap<string, string>,
  agentScopeOf: ScopeOf,
): RecordWriteLink[] {
  const seen = new Map<string, RecordWriteLink>();
  for (const e of drafts.flatMap((d) => d.sourceEvents)) {
    if (e.traceRef === undefined || e.spanRef === undefined) continue;
    const key = `${e.traceRef}/${e.spanRef}`;
    if (seen.has(key)) continue;
    const scope = agentScopeOf(e.spanRef);
    const tool = index.findAncestor(e.spanRef, (a) => spanMap.has(a));
    // A tool above an agent scope is not the tool of what runs in it.
    const toolSpanRef =
      tool === undefined || agentScopeOf(tool) !== scope
        ? undefined
        : spanMap.get(tool);
    seen.set(key, {
      traceId: e.traceRef,
      spanRef: e.spanRef,
      ...(toolSpanRef === undefined ? {} : { toolSpanRef }),
    });
  }
  return [...seen.values()];
}

/** The drafts of the entities `dedupTurn` reads, cut by scope: the span each one describes decides. */
function scopeDrafts(
  drafts: readonly Entities[],
  scopeOf: ScopeOf,
): Map<string | undefined, Entities> {
  const out = new Map<string | undefined, Entities>();
  const at = (scope: string | undefined): Entities => {
    const known = out.get(scope);
    if (known !== undefined) return known;
    const fresh = emptyEntities();
    out.set(scope, fresh);
    return fresh;
  };
  for (const d of drafts) {
    for (const t of d.turns) at(scopeOf(t.rootSpanId)).turns.push(t);
    for (const t of d.toolCalls) at(scopeOf(t.spanRef)).toolCalls.push(t);
    for (const l of d.llmCalls) at(scopeOf(l.spanId)).llmCalls.push(l);
    for (const i of d.contextItems) {
      at(scopeOf(i.toolSpanRef)).contextItems.push(i);
    }
  }
  // What `dedupTurn` takes from the whole trace, not from a span: the outer scope sees all of it.
  const outer = at(undefined);
  outer.conversations.push(...drafts.flatMap((d) => d.conversations));
  outer.principals.push(...drafts.flatMap((d) => d.principals));
  return out;
}

/** What `dedup` knows of the turns of the trace for the stages that run after: who owns a span, and where it runs. */
interface Scopes {
  /** Root span of the turn a span belongs to; undefined for none. */
  turnOf(spanId: string): string | undefined;
  /** Step span the span runs in; undefined outside any step. */
  stepOf: ScopeOf;
  /** Nearest step with an agent of its own above the span (itself included); undefined for none. */
  agentScopeOf: ScopeOf;
}

/**
 * Turns, tool calls and items of a trace with steps: the outer scope (everything outside the step
 * spans) goes through `dedupTurn` as a trace without steps, each step scope through `dedupStep`.
 */
function dedupScoped(
  drafts: readonly Entities[],
  index: SpanIndex,
  stepSpans: ReadonlySet<string>,
): TurnEntities & { spanMap: ReadonlyMap<string, string> } & Scopes {
  const stepOf = stepScopeOf(stepSpans, index);
  // A step with no agent of its own is transparent: what runs in it belongs to the scope around it.
  const agentSteps = new Set(
    drafts
      .flatMap((d) => d.turns)
      .filter((t) => t.kind === "agent")
      .flatMap((t) => stepOf(t.rootSpanId) ?? []),
  );
  const scopeOf = stepScopeOf(agentSteps, index);
  const buckets = scopeDrafts(drafts, scopeOf);
  // An agent that runs in a step scope has a turn of its own; the turns above it lend no usage to it.
  const stepAgents = drafts
    .flatMap((d) => d.turns)
    .filter((t) => t.kind === "agent" && scopeOf(t.rootSpanId) !== undefined);
  const ownsStepTurnIn =
    (scope: string | undefined) =>
    (root: string): boolean =>
      stepAgents.some(
        (a) =>
          scopeOf(a.rootSpanId) !== scope &&
          index.isAncestor(root, a.rootSpanId),
      );
  const outer = dedupTurn(
    [buckets.get(undefined) ?? emptyEntities()],
    index,
    ownsStepTurnIn(undefined),
  );
  const outerRoot = outer.turns[0]?.rootSpanId;
  const userRef = traceUser(drafts.flatMap((d) => d.principals));
  const inSteps = [...buckets]
    .flatMap(([scope, bucket]) =>
      scope === undefined
        ? []
        : [
            {
              scope,
              scoped: dedupStep(
                bucket,
                index,
                scope,
                userRef,
                ownsStepTurnIn(scope),
              ),
            },
          ],
    )
    .sort((a, b) => a.scope.localeCompare(b.scope));
  const owners = new Map<string, ReadonlyMap<string, string>>();
  const found: ScopeEntities[] = [];
  for (const { scope, scoped } of inSteps) {
    if (scoped === undefined) continue;
    owners.set(scope, scoped.owners);
    found.push(scoped);
  }
  const turnOf = (span: string): string | undefined => {
    const scope = scopeOf(span);
    if (scope === undefined) return outerRoot;
    const own = owners.get(scope);
    if (own === undefined) return undefined;
    const hit = own.has(span)
      ? span
      : index.findAncestor(span, (a) => own.has(a));
    return hit === undefined ? undefined : own.get(hit);
  };
  return {
    turns: [...outer.turns, ...found.flatMap((f) => f.turns)],
    toolCalls: [...outer.toolCalls, ...found.flatMap((f) => f.toolCalls)],
    contextItems: [
      ...outer.contextItems,
      ...found.flatMap((f) => f.contextItems),
    ],
    spanMap: new Map([
      ...outer.spanMap,
      ...found.flatMap((f) => [...f.spanMap]),
    ]),
    turnOf,
    stepOf,
    agentScopeOf: scopeOf,
  };
}

/**
 * Unites the drafts of one trace (see the file header and `operations.ts`). `spans` are all the
 * spans of the trace, also those no adapter described.
 */
export function dedup(
  drafts: readonly Entities[],
  spans: readonly SpanInfo[],
): TraceEntities {
  const index = new SpanIndex(spans);
  const stepSpans = new Set(
    drafts.flatMap((d) => d.steps.map((s) => s.spanId)),
  );
  let scopes: Scopes;
  let core: TurnEntities & { spanMap: ReadonlyMap<string, string> };
  if (stepSpans.size === 0) {
    // No step: the trace has one turn or none, and it owns every span (the rules of today).
    const { spanMap, ...single } = dedupTurn(drafts, index);
    const root = single.turns[0]?.rootSpanId;
    core = { ...single, spanMap };
    scopes = {
      turnOf: () => root,
      stepOf: () => undefined,
      agentScopeOf: () => undefined,
    };
  } else {
    const { turnOf, stepOf, agentScopeOf, ...scoped } = dedupScoped(
      drafts,
      index,
      stepSpans,
    );
    core = scoped;
    scopes = { turnOf, stepOf, agentScopeOf };
  }
  const spanMap = core.spanMap;
  const operations = resolveOperations(
    drafts.flatMap((d) => d.operations),
    index,
    { ...scopes, toolSpanOf: (s) => spanMap.get(s) },
  );
  const recordWrites = linkRecordWrites(
    drafts,
    index,
    spanMap,
    scopes.agentScopeOf,
  );
  // A `data.write` under a tool is a write of that tool (D17).
  const written = new Map<string, "write"[]>();
  for (const w of recordWrites) {
    if (w.toolSpanRef !== undefined) written.set(w.toolSpanRef, ["write"]);
  }
  // A tool that returned C7 records read them (D17: observed, not declared).
  const recordReaders = new Set(
    core.contextItems
      .filter((i) => i.kind === "record")
      .map((i) => i.toolSpanRef),
  );
  // The tool each tool call runs in (a sub-tool or a nested `tools/call`), by final span.
  const parentOf = new Map<string, string>();
  for (const c of core.toolCalls) {
    const around = index.findAncestor(
      c.spanRef,
      (a) => (spanMap.get(a) ?? c.spanRef) !== c.spanRef && spanMap.has(a),
    );
    const parent = around === undefined ? undefined : spanMap.get(around);
    if (parent !== undefined) parentOf.set(c.spanRef, parent);
  }
  return {
    ...core,
    toolCalls: withToolAccess(
      core.toolCalls,
      operations,
      written,
      recordReaders,
      parentOf,
    ),
    operations,
    recordWrites,
  };
}
