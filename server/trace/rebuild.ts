import { and, asc, eq, gt, sql } from "drizzle-orm";
import {
  evidenceChainHead,
  evidenceEvent,
  spanRebuildCursor,
} from "../db/schema";
import type { LedgerContext } from "../ledger";
import type { TenantTx } from "../utils/tenant";
import { chainCursor, chainEvents, projectEvents } from "./project";

/*
 * Lock order of everything that writes the span projection of a chain (take locks in this order,
 * never the other way round, or two of them can deadlock):
 *
 *   1. `evidence_chain_head` row (FOR UPDATE)
 *   2. `span_rebuild_cursor` row
 *   3. `span` rows and their child rows
 *
 * - Append (`appendSpans` + `projectionHook`): head, then the cursor (insert or compare-and-set),
 *   then its `span` rows.
 * - Purge step (`ctxflow_purge_step`): head, cursor, then it deletes the `span` rows.
 * - Rebuild batch (here): the last batch of a `last_seq` walk locks the head first; every batch
 *   then moves the cursor BEFORE it writes its `span` rows. The cursor row is created in a
 *   transaction of its own (`ensureCursor`), never inside a batch: a batch that inserted it and
 *   then waited for the head would block an append that holds the head and waits for that row.
 * - Erasure and the ledger retention sweep only touch `span` rows (step 3), so they cannot close a cycle.
 */

/** Restrict the chain head to a chain. */
const headOf = (c: LedgerContext) =>
  and(
    eq(evidenceChainHead.tenantId, c.tenantId),
    eq(evidenceChainHead.projectId, c.projectId),
    eq(evidenceChainHead.environmentId, c.environmentId),
  );

/**
 * Where the span projection of a chain stands against its ledger (the columns of
 * `span_rebuild_cursor`, see its schema comment, and the ledger head).
 */
export interface RebuildState {
  /** `seq` up to which every event has a `span` row (`0`: none, or no cursor). */
  lastSeq: number;
  /** `seq` of the ledger head (`0`: empty chain). */
  headSeq: number;
  /** Tag of the code the rows are written with (`null`: not known). */
  projectionTag: string | null;
  /** `seq` the running re-projection has reached (`null`: none is running). */
  rebuildSeq: number | null;
}

/** The cursor and the ledger head of a chain, in one statement. Read only. */
export async function rebuildState(
  tx: TenantTx,
  chain: LedgerContext,
): Promise<RebuildState> {
  const [row] = await tx
    .select({
      headSeq: evidenceChainHead.seq,
      lastSeq: spanRebuildCursor.lastSeq,
      projectionTag: spanRebuildCursor.projectionTag,
      rebuildSeq: spanRebuildCursor.rebuildSeq,
    })
    .from(evidenceChainHead)
    .leftJoin(
      spanRebuildCursor,
      and(
        eq(spanRebuildCursor.tenantId, evidenceChainHead.tenantId),
        eq(spanRebuildCursor.projectId, evidenceChainHead.projectId),
        eq(spanRebuildCursor.environmentId, evidenceChainHead.environmentId),
      ),
    )
    .where(headOf(chain));
  return {
    headSeq: row?.headSeq ?? 0,
    lastSeq: row?.lastSeq ?? 0,
    projectionTag: row?.projectionTag ?? null,
    rebuildSeq: row?.rebuildSeq ?? null,
  };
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

/** Which cursor a rebuild walks: `last_seq` (catch up a chain that is behind) or `rebuild_seq` (project it all again). */
export type RebuildCursor = "last_seq" | "rebuild_seq";

/** Creates the cursor row when missing, in a transaction of its own before a walk (lock order above). */
export async function ensureCursor(
  tx: TenantTx,
  chain: LedgerContext,
): Promise<void> {
  await tx.insert(spanRebuildCursor).values(chain).onConflictDoNothing();
}

/**
 * Starts the re-projection of a chain with the code `tag`: `rebuild_seq` goes to `0` and
 * `projection_tag` to `tag`. A walk that is already running for the same `tag` is left as it is
 * (it resumes); one for another tag starts again. `last_seq` is never touched, and the `span` rows
 * stay (and are served) until a batch writes them again.
 */
export async function startRebuild(
  tx: TenantTx,
  chain: LedgerContext,
  tag: string,
): Promise<void> {
  await ensureCursor(tx, chain);
  await tx
    .update(spanRebuildCursor)
    .set({ rebuildSeq: 0, projectionTag: tag, updatedAt: new Date() })
    .where(
      and(
        chainCursor(chain),
        sql`(${spanRebuildCursor.rebuildSeq} is null or ${spanRebuildCursor.projectionTag} is distinct from ${tag})`,
      ),
    );
}

/**
 * Records that the chain is written whole by the code `tag` (a catch-up that begins at the first
 * event does that, even if it is interrupted: the chain stays behind its head until it ends), so
 * no separate re-projection is left to do.
 */
export async function markProjected(
  tx: TenantTx,
  chain: LedgerContext,
  tag: string,
): Promise<void> {
  await ensureCursor(tx, chain);
  await tx
    .update(spanRebuildCursor)
    .set({ projectionTag: tag, rebuildSeq: null, updatedAt: new Date() })
    .where(chainCursor(chain));
}

/**
 * Projects the next `size` ledger events after the cursor `which` in one transaction: reads the
 * ledger by `(chain, seq)`, moves the cursor with a compare-and-set, then writes only the rows of
 * those events. The last batch of a `last_seq` walk locks the chain head first, so `last_seq` ends
 * at the head even when an append commits meanwhile; the compare-and-set of a `rebuild_seq` walk
 * includes `projection_tag = tag`, so a walk of other code cannot move it. Returns `null` when the
 * walk is over for this process (no event left, cleared by another process, or taken over).
 */
export async function rebuildBatch(
  tx: TenantTx,
  chain: LedgerContext,
  size: number,
  which: RebuildCursor,
  tag: string,
): Promise<RebuildBatch | null> {
  const column =
    which === "last_seq"
      ? spanRebuildCursor.lastSeq
      : spanRebuildCursor.rebuildSeq;
  const [cursor] = await tx
    .select({ seq: column, tag: spanRebuildCursor.projectionTag })
    .from(spanRebuildCursor)
    .where(chainCursor(chain));
  if (!cursor || cursor.seq === null) return null;
  if (which === "rebuild_seq" && cursor.tag !== tag) return null;
  const from = cursor.seq;
  const readEvents = () =>
    tx
      .select()
      .from(evidenceEvent)
      .where(and(chainEvents(chain), gt(evidenceEvent.seq, from)))
      .orderBy(asc(evidenceEvent.seq))
      .limit(size);
  let events = await readEvents();
  if (which === "last_seq" && events.length < size) {
    // The end of the ledger: an append that committed after the read above moved the head but not
    // `last_seq` (the hook only moves it from the old head). Lock the head, as an append does
    // (head first), and read again: no append can commit until this batch ends.
    await tx
      .select({ seq: evidenceChainHead.seq })
      .from(evidenceChainHead)
      .where(headOf(chain))
      .for("update");
    events = await readEvents();
  }
  const last = events.at(-1);
  if (!last && which === "last_seq") return null;
  const moved = await tx
    .update(spanRebuildCursor)
    .set(
      which === "last_seq"
        ? { lastSeq: last?.seq ?? from, updatedAt: new Date() }
        : { rebuildSeq: last?.seq ?? null, updatedAt: new Date() },
    )
    .where(
      which === "last_seq"
        ? and(chainCursor(chain), eq(spanRebuildCursor.lastSeq, from))
        : and(
            chainCursor(chain),
            eq(spanRebuildCursor.rebuildSeq, from),
            eq(spanRebuildCursor.projectionTag, tag),
          ),
    )
    .returning({ environmentId: spanRebuildCursor.environmentId });
  if (moved.length === 0)
    return which === "last_seq" ? { events: 0, spans: 0, lastSeq: from } : null;
  if (!last) return null;
  const spans = await projectEvents(tx, chain, events);
  return { events: events.length, spans, lastSeq: last.seq };
}
