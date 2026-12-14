/**
 * Refs of conversations and turns, the id in every URL. They are computed from the spans (no table
 * behind them; the conversation ref is also a column of `span`, written at projection), so they are
 * the same after any rebuild:
 * - a turn ref is `<trace id>-<turn span id>` (`turnRef`): the natural key of the turn;
 * - a conversation ref is `stableRef(environment id, conversation key)`, a hash (the key is never in a URL).
 * Reads resolve a ref inside the caller's tenant transaction, scoped to the environment, so a ref
 * of another environment or tenant finds nothing (404), same as one that is not there.
 */
import { and, eq } from "drizzle-orm";
import { span } from "../db/schema";
import type { LedgerContext } from "../ledger";
import type { TraceTurn } from "../trace/label";
import { conversationRefOf } from "../trace/refs";
import { turnRef } from "../utils/ref";
import { dbOf, type Tx, type TenantTx } from "../utils/tenant";
import { inChain } from "./slice.repo";
import { labelTraces, type LabeledTrace } from "./trace-labels.repo";

/** The natural key of a turn: its trace and its turn span. */
export interface TurnKey {
  traceId: string;
  spanId: string;
}

/** The ref of a turn: `<trace id>-<turn span id>`. */
export const turnRefOf = (key: TurnKey): string =>
  turnRef(key.traceId, key.spanId);

const TURN_REF = /^([0-9a-fA-F]+)-([0-9a-fA-F]+)$/;

/** The key a turn ref names, or null when the text is not a turn ref (nothing is looked up). */
export function parseTurnRef(ref: string): TurnKey | null {
  const m = TURN_REF.exec(ref);
  return m === null ? null : { traceId: m[1]!, spanId: m[2]! };
}

export { conversationRefOf };

/**
 * The conversation key of a ref, when the environment has a span with that ref; null otherwise.
 * One probe of index `span_conversation_ref_idx` (the ref is a hash, stored in `span.conversation_ref`).
 */
export async function resolveConversationRef(
  tx: Tx,
  chain: LedgerContext,
  ref: string,
): Promise<string | null> {
  const [found] = await dbOf(tx)
    .select({ key: span.conversationKey })
    .from(span)
    .where(and(...inChain(span, chain), eq(span.conversationRef, ref)))
    .limit(1);
  return found?.key ?? null;
}

/** A resolved turn: its key and ref, the turn `labelTrace` found, and the trace it came from. */
export interface ResolvedTurn {
  key: TurnKey;
  ref: string;
  turn: TraceTurn;
  trace: LabeledTrace;
}

/**
 * The turn a ref names, or null when the environment has no such turn. It loads the latest span
 * versions of the one trace and runs `labelTrace`: the ref is a turn only if the rules say its span
 * is one.
 */
export async function resolveTurnRef(
  tx: Tx,
  chain: LedgerContext,
  ref: string,
): Promise<ResolvedTurn | null> {
  const key = parseTurnRef(ref);
  if (key === null) return null;
  const trace = (await labelTraces(tx, chain, [key.traceId])).get(key.traceId);
  const found = trace?.labels.turns.find((t) => t.turnSpanId === key.spanId);
  return trace === undefined || found === undefined
    ? null
    : { key, ref: turnRefOf(key), turn: found, trace };
}

/** The refs of the turns of a trace, in turn order (start time); empty for an unknown trace. */
export async function turnRefsOfTrace(
  tx: Tx | TenantTx,
  chain: LedgerContext,
  traceId: string,
): Promise<string[]> {
  const trace = (await labelTraces(tx, chain, [traceId])).get(traceId);
  return (trace?.labels.turns ?? []).map((t) => turnRef(traceId, t.turnSpanId));
}
