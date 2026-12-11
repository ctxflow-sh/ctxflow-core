/**
 * What a user owns inside candidate traces, per turn. The erasure is per trace (it takes a whole
 * trace), but what an access request counts or exports is per turn: a user's turns are the turns
 * whose resolved end user (`labelTrace`, the rule of Conversations and Tools) is that user, and
 * their spans are the spans labelled with those turns. Other users' turns, and spans outside any
 * turn, are never the user's.
 */
import { MAX_TRACES_PER_LOAD, labelTraces } from "../analytics/trace-labels";
import type { LedgerContext } from "../ledger";
import type { TraceLabels } from "../trace/label";
import type { TenantTx } from "../utils/tenant";

/** A turn of another user (or of no user) that shares a trace with the user's turns. */
export interface OtherTurn {
  userRef: string | null;
  conversation: string | null;
}

/** The user's share of a set of traces. */
export interface EndUserTurns {
  /** `trace_id` -> `span_id`s of the user's turns. */
  spansByTrace: Map<string, string[]>;
  turns: number;
  conversations: number;
  spans: number;
  /** Turns of the same traces that are not the user's. */
  others: OtherTurn[];
}

/** Splits the turns of one labelled trace into the user's and the others'. */
function splitTrace(
  labels: TraceLabels,
  userId: string,
  into: EndUserTurns,
  conversations: Set<string>,
): string[] {
  const mine = new Set<string>();
  for (const turn of labels.turns) {
    if (turn.endUser === userId) {
      into.turns += 1;
      mine.add(turn.turnSpanId);
      if (turn.conversation.value !== null)
        conversations.add(turn.conversation.value);
    } else {
      into.others.push({
        userRef: turn.endUser,
        conversation: turn.conversation.value,
      });
    }
  }
  return [...labels.spans.values()]
    .filter((l) => l.turn.value !== null && mine.has(l.turn.value))
    .map((l) => l.spanId);
}

/**
 * Resolves the user's turns inside `traceIds` (already narrowed by the end-user lookup): loads
 * the latest span versions of those traces only, in chunks, and labels each trace.
 */
export async function endUserTurns(
  tx: TenantTx,
  chain: LedgerContext,
  userId: string,
  traceIds: readonly string[],
): Promise<EndUserTurns> {
  const out: EndUserTurns = {
    spansByTrace: new Map(),
    turns: 0,
    conversations: 0,
    spans: 0,
    others: [],
  };
  const conversations = new Set<string>();
  for (let i = 0; i < traceIds.length; i += MAX_TRACES_PER_LOAD) {
    const labeled = await labelTraces(
      tx,
      chain,
      traceIds.slice(i, i + MAX_TRACES_PER_LOAD),
    );
    for (const [traceId, { labels }] of labeled) {
      const spanIds = splitTrace(labels, userId, out, conversations);
      if (spanIds.length > 0) out.spansByTrace.set(traceId, spanIds);
      out.spans += spanIds.length;
    }
  }
  out.conversations = conversations.size;
  return out;
}
