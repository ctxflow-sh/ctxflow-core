import type { TraceIndexing } from "#shared/trace-read";
import { and, asc, eq, gt } from "drizzle-orm";
import {
  evidenceChainHead,
  evidenceEvent,
  spanProjectionCursor,
} from "../db/schema";
import type { LedgerContext } from "../ledger";
import type { TenantTx } from "../utils/tenant";
import { chainCursor, chainEvents, projectEvents } from "./project";
/** Advance an eligible chain by one bounded batch and report readiness. */
export async function catchUp(
  tx: TenantTx,
  chain: LedgerContext,
): Promise<TraceIndexing> {
  await tx.insert(spanProjectionCursor).values(chain).onConflictDoNothing();
  const [cursor] = await tx
    .select()
    .from(spanProjectionCursor)
    .where(chainCursor(chain))
    .for("update");
  if (!cursor) throw new Error("trace cursor unavailable");
  let last = cursor.lastSeq;
  const headFilter = and(
    eq(evidenceChainHead.tenantId, chain.tenantId),
    eq(evidenceChainHead.projectId, chain.projectId),
    eq(evidenceChainHead.environmentId, chain.environmentId),
  );
  const [before] = await tx
    .select({ seq: evidenceChainHead.seq })
    .from(evidenceChainHead)
    .where(headFilter);
  if (
    last < (before?.seq ?? 0) &&
    (!cursor.attemptedAt || Date.now() - cursor.attemptedAt.getTime() >= 60000)
  ) {
    const events = await tx
      .select()
      .from(evidenceEvent)
      .where(and(chainEvents(chain), gt(evidenceEvent.seq, last)))
      .orderBy(asc(evidenceEvent.seq))
      .limit(1000);
    await projectEvents(tx, chain, events);
    last = events.at(-1)?.seq ?? last;
    await tx
      .update(spanProjectionCursor)
      .set({ lastSeq: last, attemptedAt: new Date(), updatedAt: new Date() })
      .where(chainCursor(chain));
  }
  const [head] = await tx
    .select({ seq: evidenceChainHead.seq })
    .from(evidenceChainHead)
    .where(headFilter);
  return {
    state:
      last >= (head?.seq ?? 0) ? ("ready" as const) : ("building" as const),
  };
}
