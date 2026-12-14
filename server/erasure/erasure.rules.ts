/**
 * Pure rules of the end-user erasure: what a user owns inside candidate traces, per turn, and how
 * the search result is put together. The erasure is per trace (it takes a whole trace), but the
 * counts are per turn: a user's turns are the turns whose resolved end user (`labelTrace`, the
 * rule of Conversations and Tools) is that user, and their spans are the spans labelled with those
 * turns. Other users' turns, turns that resolve to no user, and spans outside any turn are never
 * counted as the user's; they are reported apart, because the erasure takes them too.
 */
import {
  SHARED_USERS_SHOWN,
  MAX_LABELED_TRACES,
  type EndUserSearchResult,
  type PendingErasureList,
  type SharedUser,
} from "#shared/end-user-erasure";
import { graceEnd } from "#shared/purge";
import type { LabelSpan, TraceLabels } from "../trace/label";

/** Who asks, for what: the tenant is the caller's, never the client's. */
export interface Scope {
  tenantId: string;
  projectId: string;
}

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

/** Working state of one `endUserTurns` call. */
export interface TurnsAcc {
  out: EndUserTurns;
  conversations: Set<string>;
  others: Map<string, OtherUser>;
}

/** An empty accumulator for `traceCount` candidate traces. */
export function newTurnsAcc(traceCount: number): TurnsAcc {
  return {
    out: {
      turns: 0,
      conversations: 0,
      spans: 0,
      unresolvedTurns: 0,
      others: [],
      partial: traceCount > MAX_LABELED_TRACES,
    },
    conversations: new Set(),
    others: new Map(),
  };
}

/** The traces an `endUserTurns` call reads at most. */
export function labeledTraceIds(traceIds: readonly string[]): string[] {
  return traceIds.slice(0, MAX_LABELED_TRACES);
}

const otherOf = (acc: TurnsAcc, userRef: string): OtherUser => {
  let o = acc.others.get(userRef);
  if (!o) {
    o = { userRef, turns: 0, conversations: [] };
    acc.others.set(userRef, o);
  }
  return o;
};

/** Records a turn of another user in `others` (at most a few conversation refs each). */
function addOtherTurn(
  acc: TurnsAcc,
  userRef: string,
  conversation: string | null,
) {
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
export function addTrace(
  acc: TurnsAcc,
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

/** The result of an accumulator once every trace is added. */
export function finishTurns(acc: TurnsAcc): EndUserTurns {
  acc.out.conversations = acc.conversations.size;
  acc.out.others = [...acc.others.values()];
  return acc.out;
}

/** One environment of the search: the traces found and the user's own counts in them. */
export interface SearchRow {
  environment: string;
  traces: number;
  spans: number;
  conversations: number;
  turns: number;
}

/** The pending erasure of the user, if any. */
export interface PendingOf {
  id: string;
  requestedAt: Date;
}

/** The search result: per-environment rows, the users that share the traces, and the pending request. */
export function searchResult(
  userId: string,
  rows: SearchRow[],
  users: SharedUser[],
  unresolvedTurns: number,
  partial: boolean,
  pending: PendingOf | undefined,
): EndUserSearchResult {
  users.sort(
    (a, b) =>
      b.turns - a.turns ||
      a.userRef.localeCompare(b.userRef) ||
      a.environment.localeCompare(b.environment),
  );
  return {
    userId,
    rows,
    shared: {
      users: users.slice(0, SHARED_USERS_SHOWN),
      usersMore: Math.max(0, users.length - SHARED_USERS_SHOWN),
      unresolvedTurns,
      partial,
    },
    pending: pending
      ? { userId, eraseAt: graceEnd(pending.requestedAt).toISOString() }
      : null,
  };
}

/** One pending erasure as the database lists it (`userRef` is null once the user ref is gone). */
interface PendingRow {
  userRef: string | null;
  requestedBy: string | null;
  requestedAt: Date;
}

/** The pending-erasure list of the rows of the project, without the rows that lost their user ref. */
export function pendingList(rows: readonly PendingRow[]): PendingErasureList {
  return {
    erasures: rows.flatMap((r) =>
      r.userRef === null
        ? []
        : [
            {
              userId: r.userRef,
              requestedBy: r.requestedBy,
              requestedAt: r.requestedAt.toISOString(),
              eraseAt: graceEnd(r.requestedAt).toISOString(),
            },
          ],
    ),
  };
}
