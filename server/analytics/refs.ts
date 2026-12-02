/**
 * Refs of conversations and turns (see `server/utils/ref.ts`): the id in every URL. Reads resolve a
 * ref to the row id inside the caller's tenant transaction, scoped to the environment, so a ref of
 * another environment or tenant finds nothing (404), same as an id that is not there.
 */
import { and, eq, inArray } from "drizzle-orm";
import { conversation, turn } from "../db/schema";
import type { LedgerContext } from "../ledger";
import type { TenantTx } from "../utils/tenant";
import { inChain } from "./slice";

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
