/**
 * Capabilities with no S-signal of their own (`DERIVED_CAPABILITIES`): whether the environment has
 * calls, record reads or record writes, and the time of the latest one. Each is one bounded read
 * (`max()` on the index of the call times, or the newest row of its kind) under the caller's tenant
 * transaction. Pure function of the database.
 */
import { and, desc, eq, max, sql } from "drizzle-orm";
import {
  DERIVED_CAPABILITIES,
  DERIVED_CAPABILITY_IDS,
  type DerivedCapability,
  type DerivedCapabilityId,
} from "#shared/capabilities";
import {
  callOperation,
  contextItem,
  sourceEvent,
  toolCall,
  turn,
} from "../db/schema";
import type { LedgerContext } from "../ledger";
import type { TenantTx } from "../utils/tenant";
import { inChain } from "./slice";

/** The result of one read: whether there is a row, and the time of the latest one when it has one. */
interface Seen {
  present: boolean;
  lastSeen: Date | null;
}

/** Latest call (HTTP, database or MCP), turn or not. */
async function callsSeen(tx: TenantTx, chain: LedgerContext): Promise<Seen> {
  const [row] = await tx
    .select({ at: max(callOperation.startedAt) })
    .from(callOperation)
    .where(and(...inChain(callOperation, chain)));
  return { present: row?.at != null, lastSeen: row?.at ?? null };
}

/**
 * Newest record item a tool call returned, by the time of the read: the call's start, else the
 * turn's (row ids are new after a replay). The `kind` filter is a literal, not a parameter, so the
 * partial index `context_item_record_idx` serves it.
 */
async function recordReadsSeen(
  tx: TenantTx,
  chain: LedgerContext,
): Promise<Seen> {
  const readAt = sql`coalesce(${toolCall.startedAt}, ${turn.startedAt})`;
  const [row] = await tx
    .select({ call: toolCall.startedAt, turn: turn.startedAt })
    .from(contextItem)
    .innerJoin(toolCall, eq(toolCall.id, contextItem.toolCallId))
    .innerJoin(turn, eq(turn.id, toolCall.turnId))
    .where(
      and(...inChain(contextItem, chain), sql`${contextItem.kind} = 'record'`),
    )
    .orderBy(desc(readAt))
    .limit(1);
  return row === undefined
    ? { present: false, lastSeen: null }
    : { present: true, lastSeen: row.call ?? row.turn };
}

/** Latest `record` source event (a `data.write` span); the literal `kind` uses `source_event_record_idx`. */
async function recordWritesSeen(
  tx: TenantTx,
  chain: LedgerContext,
): Promise<Seen> {
  const [row] = await tx
    .select({ at: max(sourceEvent.observedAt) })
    .from(sourceEvent)
    .where(
      and(...inChain(sourceEvent, chain), sql`${sourceEvent.kind} = 'record'`),
    );
  // `observed_at` is read as text: a Date is made of it here.
  return row?.at == null
    ? { present: false, lastSeen: null }
    : { present: true, lastSeen: new Date(row.at) };
}

/** Calls, record reads and record writes of the environment, in the order of the catalog. */
export async function derivedCapabilities(
  tx: TenantTx,
  chain: LedgerContext,
): Promise<DerivedCapability[]> {
  const [calls, recordReads, recordWrites] = await Promise.all([
    callsSeen(tx, chain),
    recordReadsSeen(tx, chain),
    recordWritesSeen(tx, chain),
  ]);
  const seen: Record<DerivedCapabilityId, Seen> = {
    calls,
    record_reads: recordReads,
    record_writes: recordWrites,
  };
  return DERIVED_CAPABILITY_IDS.map((id): DerivedCapability => ({
    id,
    name: DERIVED_CAPABILITIES[id].name,
    side: DERIVED_CAPABILITIES[id].side,
    present: seen[id].present,
    lastSeen: seen[id].lastSeen?.toISOString() ?? null,
    unlockedBy: seen[id].present ? null : DERIVED_CAPABILITIES[id].unlockedBy,
  }));
}
