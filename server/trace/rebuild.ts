import { and, asc, eq, gt } from "drizzle-orm";
import {
  evidenceChainHead,
  evidenceEvent,
  spanRebuildCursor,
} from "../db/schema";
import type { LedgerContext } from "../ledger";
import type { TenantTx } from "../utils/tenant";
import { chainCursor, chainEvents, projectEvents } from "./project";

/** Where the span projection of a chain stands against its ledger. */
export interface RebuildState {
  /** `seq` up to which the projection is complete (`0`: none). */
  lastSeq: number;
  /** `seq` of the ledger head (`0`: empty chain). */
  headSeq: number;
}

/** The cursor and the ledger head of a chain. Read only: it never creates the cursor row. */
export async function rebuildState(
  tx: TenantTx,
  chain: LedgerContext,
): Promise<RebuildState> {
  const [[cursor], [head]] = await Promise.all([
    tx
      .select({ lastSeq: spanRebuildCursor.lastSeq })
      .from(spanRebuildCursor)
      .where(chainCursor(chain)),
    tx
      .select({ seq: evidenceChainHead.seq })
      .from(evidenceChainHead)
      .where(
        and(
          eq(evidenceChainHead.tenantId, chain.tenantId),
          eq(evidenceChainHead.projectId, chain.projectId),
          eq(evidenceChainHead.environmentId, chain.environmentId),
        ),
      ),
  ]);
  return { lastSeq: cursor?.lastSeq ?? 0, headSeq: head?.seq ?? 0 };
}

/** What one batch of a rebuild did. */
export interface RebuildBatch {
  /** Ledger events read (every kind). */
  events: number;
  /** `span` rows written (one per live span event). */
  spans: number;
  /** `seq` of the last event read; the cursor now stands here. */
  lastSeq: number;
}

/**
 * Starts a full rebuild of a chain: the cursor goes back to `0`, so the next batches read the
 * ledger from its first event. The `span` rows stay (and are served) until a batch overwrites them.
 */
export async function resetRebuild(
  tx: TenantTx,
  chain: LedgerContext,
): Promise<void> {
  await tx.insert(spanRebuildCursor).values(chain).onConflictDoNothing();
  await tx
    .update(spanRebuildCursor)
    .set({ lastSeq: 0, updatedAt: new Date() })
    .where(chainCursor(chain));
}

/**
 * Projects the next `size` ledger events of a chain after its cursor, in one transaction, and moves
 * the cursor to the last one read. It reads the ledger by `(chain, seq)` range and writes only the
 * rows of those events (`projectEvents` upserts on `(chain, seq)` and replaces their child rows).
 * It takes no lock on the chain: the cursor moves with a compare-and-set on the value it read, so
 * an append that moved it first makes this one a no-op for the cursor only (its rows are the same
 * ones, written again). Returns `null` when the cursor is at the end of the ledger.
 */
export async function rebuildBatch(
  tx: TenantTx,
  chain: LedgerContext,
  size: number,
): Promise<RebuildBatch | null> {
  await tx.insert(spanRebuildCursor).values(chain).onConflictDoNothing();
  const [cursor] = await tx
    .select({ lastSeq: spanRebuildCursor.lastSeq })
    .from(spanRebuildCursor)
    .where(chainCursor(chain));
  if (!cursor) throw new Error("span rebuild cursor unavailable");
  const events = await tx
    .select()
    .from(evidenceEvent)
    .where(and(chainEvents(chain), gt(evidenceEvent.seq, cursor.lastSeq)))
    .orderBy(asc(evidenceEvent.seq))
    .limit(size);
  const last = events.at(-1);
  if (!last) return null;
  const spans = await projectEvents(tx, chain, events);
  await tx
    .update(spanRebuildCursor)
    .set({ lastSeq: last.seq, updatedAt: new Date() })
    .where(
      and(chainCursor(chain), eq(spanRebuildCursor.lastSeq, cursor.lastSeq)),
    );
  return { events: events.length, spans, lastSeq: last.seq };
}
