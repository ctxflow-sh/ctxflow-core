/**
 * What a user owns inside candidate traces, per turn. The erasure is per trace (it takes a whole
 * trace), but the counts are per turn: a user's turns are the turns whose resolved end user
 * (`labelTrace`, the rule of Conversations and Tools) is that user, and their spans are the spans
 * labelled with those turns. Other users' turns, turns that resolve to no user, and spans outside
 * any turn are never counted as the user's; they are reported apart, because the erasure takes
 * them too.
 */
import {
  MAX_TRACES_PER_LOAD,
  labelTraces,
} from "../analytics/trace-labels.repo";
import { MAX_LABELED_TRACES } from "#shared/end-user-erasure";
import type { LedgerContext } from "../ledger";
import type { LabelSpan, TraceLabels } from "../trace/label";
import type { TenantTx } from "../utils/tenant";

/** Conversation refs kept per other user. */
const CONVERSATIONS_SHOWN = 5;

/** Another end-user id marked in the traces, with the turns that resolve to it. */
interface OtherUser {
  userRef: string;
  /** Turns of the traces that resolve to this user (0 when no turn resolves to it). */
  turns: number;
  conversations: string[];
}

/** The user's share of a set of traces. */
export interface EndUserTurns {
  turns: number;
  conversations: number;
  spans: number;
  /** Turns of the traces that resolve to no end user (they can include the user's own). */
  unresolvedTurns: number;
  /** Other end-user ids marked on any span of the traces. */
  others: OtherUser[];
  /** True when the traces were more than `MAX_LABELED_TRACES`: the numbers are a lower bound. */
  partial: boolean;
}

/** Working state of one call. */
interface Acc {
  out: EndUserTurns;
  conversations: Set<string>;
  others: Map<string, OtherUser>;
}

const otherOf = (acc: Acc, userRef: string): OtherUser => {
  let o = acc.others.get(userRef);
  if (!o) {
    o = { userRef, turns: 0, conversations: [] };
    acc.others.set(userRef, o);
  }
  return o;
};

/** Records a turn of another user in `others` (at most a few conversation refs each). */
function addOtherTurn(acc: Acc, userRef: string, conversation: string | null) {
  const o = otherOf(acc, userRef);
  o.turns += 1;
  if (
    conversation !== null &&
    !o.conversations.includes(conversation) &&
    o.conversations.length < CONVERSATIONS_SHOWN
  )
    o.conversations.push(conversation);
}

/** Adds one labelled trace: the user's turns and spans, and everyone else found in it. */
function addTrace(
  acc: Acc,
  userId: string,
  spans: readonly LabelSpan[],
  labels: TraceLabels,
): void {
  const mine = new Set<string>();
  for (const turn of labels.turns) {
    const conversation = turn.conversation.value;
    if (turn.endUser === userId) {
      acc.out.turns += 1;
      mine.add(turn.turnSpanId);
      if (conversation !== null) acc.conversations.add(conversation);
    } else if (turn.endUser === null) {
      acc.out.unresolvedTurns += 1;
    } else {
      addOtherTurn(acc, turn.endUser, conversation);
    }
  }
  for (const s of spans) {
    if (s.endUserRef !== null && s.endUserRef !== userId)
      otherOf(acc, s.endUserRef);
    const turnId = labels.spans.get(s.spanId)?.turn.value ?? null;
    if (turnId !== null && mine.has(turnId)) acc.out.spans += 1;
  }
}

/**
 * Resolves the user's turns inside `traceIds` (already narrowed by the end-user lookup): loads
 * the latest span versions of those traces only, in chunks, and labels each trace. At most
 * `MAX_LABELED_TRACES` traces are read.
 */
export async function endUserTurns(
  tx: TenantTx,
  chain: LedgerContext,
  userId: string,
  traceIds: readonly string[],
): Promise<EndUserTurns> {
  const out: EndUserTurns = {
    turns: 0,
    conversations: 0,
    spans: 0,
    unresolvedTurns: 0,
    others: [],
    partial: traceIds.length > MAX_LABELED_TRACES,
  };
  const acc: Acc = { out, conversations: new Set(), others: new Map() };
  const ids = traceIds.slice(0, MAX_LABELED_TRACES);
  for (let i = 0; i < ids.length; i += MAX_TRACES_PER_LOAD) {
    const labeled = await labelTraces(
      tx,
      chain,
      ids.slice(i, i + MAX_TRACES_PER_LOAD),
    );
    for (const { spans, labels } of labeled.values())
      addTrace(acc, userId, spans, labels);
  }
  out.conversations = acc.conversations.size;
  out.others = [...acc.others.values()];
  return out;
}
