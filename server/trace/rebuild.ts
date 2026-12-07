import { and, asc, eq, gt, sql } from "drizzle-orm";
import {
  evidenceChainHead,
  evidenceEvent,
  spanRebuildCursor,
} from "../db/schema";
import type { LedgerContext } from "../ledger";
import type { TenantTx } from "../utils/tenant";
import { chainCursor, chainEvents, projectEvents } from "./project";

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

/** Restrict the chain head to a chain. */
const headOf = (c: LedgerContext) =>
  and(
    eq(evidenceChainHead.tenantId, c.tenantId),
    eq(evidenceChainHead.projectId, c.projectId),
    eq(evidenceChainHead.environmentId, c.environmentId),
  );

/** The cursor and the ledger head of a chain. Read only: it never creates the cursor row. */
export async function rebuildState(
  tx: TenantTx,
  chain: LedgerContext,
): Promise<RebuildState> {
  const [[cursor], [head]] = await Promise.all([
    tx
      .select({
        lastSeq: spanRebuildCursor.lastSeq,
        projectionTag: spanRebuildCursor.projectionTag,
        rebuildSeq: spanRebuildCursor.rebuildSeq,
      })
      .from(spanRebuildCursor)
      .where(chainCursor(chain)),
    tx
      .select({ seq: evidenceChainHead.seq })
      .from(evidenceChainHead)
      .where(headOf(chain)),
  ]);
  return {
    lastSeq: cursor?.lastSeq ?? 0,
    headSeq: head?.seq ?? 0,
    projectionTag: cursor?.projectionTag ?? null,
    rebuildSeq: cursor?.rebuildSeq ?? null,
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
  await tx.insert(spanRebuildCursor).values(chain).onConflictDoNothing();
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
 * Records that every event of the chain was projected with the code `tag` (a catch-up that began
 * at the first event): no re-projection is left to do.
 */
export async function markProjected(
  tx: TenantTx,
  chain: LedgerContext,
  tag: string,
): Promise<void> {
  await tx
    .update(spanRebuildCursor)
    .set({ projectionTag: tag, rebuildSeq: null, updatedAt: new Date() })
    .where(chainCursor(chain));
}

/**
 * Projects the next `size` ledger events of a chain after the cursor `which`, in one transaction,
 * and moves that cursor to the last one read. It reads the ledger by `(chain, seq)` range and
 * writes only the rows of those events (`projectEvents` upserts on `(chain, seq)` and replaces
 * their child rows). It takes no lock on the chain: the cursor moves with a compare-and-set on the
 * value it read, so an append that moved it first makes this one a no-op for the cursor only (its
 * rows are the same ones, written again); only the last batch of a `last_seq` walk locks the chain
 * head, briefly (see below). Returns `null` when no event is left after the cursor;
 * for `rebuild_seq` that ends the re-projection (the cursor is cleared).
 */
export async function rebuildBatch(
  tx: TenantTx,
  chain: LedgerContext,
  size: number,
  which: RebuildCursor,
): Promise<RebuildBatch | null> {
  const column =
    which === "last_seq"
      ? spanRebuildCursor.lastSeq
      : spanRebuildCursor.rebuildSeq;
  await tx.insert(spanRebuildCursor).values(chain).onConflictDoNothing();
  const [cursor] = await tx
    .select({ seq: column })
    .from(spanRebuildCursor)
    .where(chainCursor(chain));
  if (cursor?.seq === undefined || cursor.seq === null)
    throw new Error("span rebuild cursor unavailable");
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
    // `last_seq` (the hook only moves it from the old head). Lock the head, as an append does (head
    // first, then the cursor), and read again: no append can commit until this batch ends, so
    // `last_seq` ends at the head. The lock lasts one batch of fewer than `size` events.
    await tx
      .select({ seq: evidenceChainHead.seq })
      .from(evidenceChainHead)
      .where(headOf(chain))
      .for("update");
    events = await readEvents();
  }
  const last = events.at(-1);
  const set =
    which === "last_seq"
      ? { lastSeq: last?.seq ?? cursor.seq, updatedAt: new Date() }
      : { rebuildSeq: last?.seq ?? null, updatedAt: new Date() };
  if (!last) {
    if (which === "rebuild_seq")
      await tx
        .update(spanRebuildCursor)
        .set(set)
        .where(and(chainCursor(chain), eq(column, cursor.seq)));
    return null;
  }
  const spans = await projectEvents(tx, chain, events);
  await tx
    .update(spanRebuildCursor)
    .set(set)
    .where(and(chainCursor(chain), eq(column, cursor.seq)));
  return { events: events.length, spans, lastSeq: last.seq };
}
