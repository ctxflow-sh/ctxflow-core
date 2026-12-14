/**
 * Where a turn sits in its conversation: the totals of the header, the previous and next turn, and a
 * window of neighbours for the tabs. The conversation is read once (its traces, labelled), so the
 * position and the neighbours agree with the turns list by construction: the order is
 * `compareTurns` (start time, then trace and span). Pure functions of the database: the caller
 * opens the tenant transaction.
 */
import type { ConversationContext, TurnSummary } from "#shared/agent-read";
import type { LedgerContext } from "../ledger";
import type { TurnText } from "#shared/turn-text";
import { turnText } from "../text/text.repo";
import { dbOf, type Tx } from "../utils/tenant";
import { conversationCounts, conversationFacts } from "./conversations.repo";
import {
  conversationOmissionKinds,
  countsByKind,
  omissionCountsOf,
} from "./omissions.repo";
import { loadTurn, toTurnSummary, type TurnView } from "./turns.repo";

/** ISO 8601 of a timestamp text, null when absent. */
const iso = (t: string | null): string | null =>
  t === null ? null : new Date(t).toISOString();

/** Totals, position, prev and next turn and the omissions of the whole conversation of `open`. */
export async function conversationContext(
  tx: Tx,
  chain: LedgerContext,
  open: TurnView,
): Promise<ConversationContext | null> {
  if (open.conversationKey === null) return null;
  const { available } = await conversationOmissionKinds(tx, chain);
  const facts = (
    await conversationFacts(tx, chain, [open.conversationKey], available)
  ).get(open.conversationKey);
  if (facts === undefined) return null;
  const at = facts.turns.findIndex((t) => t.ref === open.ref);
  const starts = facts.turns.flatMap((t) =>
    t.turn.startedAt === null ? [] : [Date.parse(t.turn.startedAt)],
  );
  const ends = facts.turns.flatMap((t) =>
    t.turn.endedAt === null ? [] : [Date.parse(t.turn.endedAt)],
  );
  const first = starts.length === 0 ? null : Math.min(...starts);
  return {
    turnCount: facts.turns.length,
    position: at + 1,
    prevTurnRef: facts.turns[at - 1]?.ref ?? null,
    nextTurnRef: facts.turns[at + 1]?.ref ?? null,
    startedAt: first === null ? null : new Date(first).toISOString(),
    endedAt:
      ends.length === 0 ? null : new Date(Math.max(...ends)).toISOString(),
    firstSeen: iso(open.turn.startedAt) ?? new Date(first ?? 0).toISOString(),
    topics: facts.topics,
    title: facts.title,
    omissionsByKind: omissionCountsOf(
      new Set(available),
      conversationCounts(facts),
    ),
  };
}

/** Up to `radius` turns before and after `open`, and `open` itself, in order, with their omissions by kind. */
async function turnNeighbours(
  tx: Tx,
  chain: LedgerContext,
  open: TurnView,
  radius: number,
): Promise<TurnSummary[]> {
  if (open.conversationKey === null) return [];
  const { available } = await conversationOmissionKinds(tx, chain);
  const facts = (
    await conversationFacts(tx, chain, [open.conversationKey], available)
  ).get(open.conversationKey);
  if (facts === undefined) return [];
  const at = facts.turns.findIndex((t) => t.ref === open.ref);
  const kinds = new Set(available);
  return facts.turns
    .map((t, n) => ({ t, n }))
    .filter(({ n }) => Math.abs(n - at) <= radius)
    .map(({ t, n }) =>
      toTurnSummary(
        t,
        n + 1,
        omissionCountsOf(kinds, countsByKind(facts.omissions.get(t.ref) ?? [])),
      ),
    );
}

/** The neighbours of the turn `turnRef`, or null when the environment has no such turn. */
export async function readTurnNeighbours(
  tx: Tx,
  chain: LedgerContext,
  turnRef: string,
  radius: number,
): Promise<TurnSummary[] | null> {
  const open = await loadTurn(tx, chain, turnRef);
  return open === null ? null : turnNeighbours(tx, chain, open, radius);
}

/** The text of the turn `turnRef`, or null when the environment has no such turn. */
export async function readTurnText(
  tx: Tx,
  chain: LedgerContext,
  turnRef: string,
): Promise<TurnText | null> {
  const view = await loadTurn(tx, chain, turnRef);
  return view === null ? null : turnText(dbOf(tx), chain, view);
}
