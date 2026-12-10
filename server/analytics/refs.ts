/**
 * Refs of conversations and turns, the id in every URL. They are computed from the spans, with no
 * table behind them, so they are the same after any rebuild:
 * - a turn ref is `<trace id>-<turn span id>` (`turnRef`): the natural key of the turn;
 * - a conversation ref is the conversation key as base64url.
 * Reads resolve a ref inside the caller's tenant transaction, scoped to the environment, so a ref
 * of another environment or tenant finds nothing (404), same as one that is not there.
 */
import { and, eq, inArray, sql } from "drizzle-orm";
import { conversation, span, turn } from "../db/schema";
import type { LedgerContext } from "../ledger";
import type { TraceTurn } from "../trace/label";
import { turnRef } from "../utils/ref";
import type { TenantTx } from "../utils/tenant";
import { inChain } from "./slice";
import { labelTraces, type LabeledTrace } from "./trace-labels";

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

/** The ref of a conversation: its key as base64url (reversible, URL-safe, no table). */
export const conversationRefOf = (key: string): string =>
  Buffer.from(key, "utf8").toString("base64url");

/** The conversation key a ref names, or null when the text is not a ref made by `conversationRefOf`. */
export function parseConversationRef(ref: string): string | null {
  const key = Buffer.from(ref, "base64url").toString("utf8");
  return key !== "" && conversationRefOf(key) === ref ? key : null;
}

/**
 * The conversation key of a ref, when the environment has a span with that key; null otherwise.
 * One probe of index `span_conversation_idx`.
 */
export async function resolveConversationRef(
  tx: TenantTx,
  chain: LedgerContext,
  ref: string,
): Promise<string | null> {
  const key = parseConversationRef(ref);
  if (key === null) return null;
  const [found] = await tx
    .select({ one: sql<number>`1` })
    .from(span)
    .where(and(...inChain(span, chain), eq(span.conversationKey, key)))
    .limit(1);
  return found === undefined ? null : key;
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
  tx: TenantTx,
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
  tx: TenantTx,
  chain: LedgerContext,
  traceId: string,
): Promise<string[]> {
  const trace = (await labelTraces(tx, chain, [traceId])).get(traceId);
  return (trace?.labels.turns ?? []).map((t) => turnRef(traceId, t.turnSpanId));
}

// ---------------------------------------------------------------------------------------------
// Legacy: ids of the derived `turn` and `conversation` rows. The readers of the turn and
// conversation tasks still call them; each goes when its last caller resolves refs with the
// functions above.
// ---------------------------------------------------------------------------------------------

/** Id of the conversation with this ref in the environment, or null. */
export async function conversationIdByRef(
  tx: TenantTx,
  chain: LedgerContext,
  ref: string,
): Promise<number | null> {
  const [row] = await tx
    .select({ id: conversation.id })
    .from(conversation)
    .where(and(...inChain(conversation, chain), eq(conversation.ref, ref)));
  return row?.id ?? null;
}

/** Id of the turn with this ref in the environment, or null. */
export async function turnIdByRef(
  tx: TenantTx,
  chain: LedgerContext,
  ref: string,
): Promise<number | null> {
  const [row] = await tx
    .select({ id: turn.id })
    .from(turn)
    .where(and(...inChain(turn, chain), eq(turn.ref, ref)));
  return row?.id ?? null;
}

/** The ref of a turn read in the same transaction; a missing one is a broken invariant, so it throws. */
export function requireTurnRef(
  refs: ReadonlyMap<number, string>,
  turnId: number,
): string {
  const ref = refs.get(turnId);
  if (ref === undefined) throw new Error(`turn ${turnId} has no ref`);
  return ref;
}

/** Runs `read` with the id of the turn `ref`; null when the environment has no such turn. */
export async function withTurnId<T>(
  tx: TenantTx,
  chain: LedgerContext,
  ref: string,
  read: (turnId: number) => Promise<T>,
): Promise<T | null> {
  const turnId = await turnIdByRef(tx, chain, ref);
  return turnId === null ? null : read(turnId);
}

/** Refs of the turns with these ids, by id. */
export async function turnRefs(
  tx: TenantTx,
  chain: LedgerContext,
  ids: readonly number[],
): Promise<Map<number, string>> {
  if (ids.length === 0) return new Map();
  const rows = await tx
    .select({ id: turn.id, ref: turn.ref })
    .from(turn)
    .where(and(...inChain(turn, chain), inArray(turn.id, [...ids])));
  return new Map(rows.map((r) => [r.id, r.ref]));
}
