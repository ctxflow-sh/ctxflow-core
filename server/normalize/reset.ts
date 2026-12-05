/**
 * Reset of the derived data of one chain (P6): deletes every canonical row of the environment and
 * zeroes its cursor, so the next run rebuilds it from the ledger. Dead-lettered events
 * (`normalize_skipped`) are cleared too, so they are retried. Use it after bumping an
 * adapter version or fixing an adapter (derived rows keep the version that wrote them), or to
 * clear a chain stuck on a deterministic failure once the cause is fixed. The ledger is not touched.
 * The runner does the same by itself when the adapter versions a chain was normalized with differ
 * from the running code (`runner.ts`).
 */
import { and, eq } from "drizzle-orm";
import type { PgColumn } from "drizzle-orm/pg-core";
import {
  agent,
  artifact,
  artifactEdge,
  artifactVersion,
  callOperation,
  contextItem,
  conversation,
  environmentSignal,
  indexEvent,
  signalContribution,
  evidenceLink,
  normalizeCursor,
  normalizeSkipped,
  pipeline,
  principal,
  sourceEvent,
  step,
  toolCall,
  turn,
} from "../db/schema";
import type { LedgerContext } from "../ledger";
import { withTenant, type TenantTx } from "../utils/tenant";

/** Filter of one chain on a table with the chain key columns. */
function at(
  t: { tenantId: PgColumn; projectId: PgColumn; environmentId: PgColumn },
  chain: LedgerContext,
) {
  return and(
    eq(t.tenantId, chain.tenantId),
    eq(t.projectId, chain.projectId),
    eq(t.environmentId, chain.environmentId),
  );
}

/**
 * Deletes every canonical row of the chain and zeroes its cursor, in the open transaction. The
 * caller holds the lock of the cursor row. Children are deleted first (the composite FKs forbid
 * deleting a referenced parent).
 */
export async function clearDerived(
  tx: TenantTx,
  chain: LedgerContext,
): Promise<void> {
  await tx.delete(artifactEdge).where(at(artifactEdge, chain));
  await tx.delete(step).where(at(step, chain));
  await tx.delete(pipeline).where(at(pipeline, chain));
  await tx.delete(artifactVersion).where(at(artifactVersion, chain));
  await tx.delete(artifact).where(at(artifact, chain));
  await tx.delete(indexEvent).where(at(indexEvent, chain));
  await tx.delete(sourceEvent).where(at(sourceEvent, chain));
  await tx.delete(callOperation).where(at(callOperation, chain));
  await tx.delete(contextItem).where(at(contextItem, chain));
  await tx.delete(toolCall).where(at(toolCall, chain));
  await tx.delete(turn).where(at(turn, chain));
  await tx.delete(conversation).where(at(conversation, chain));
  await tx.delete(signalContribution).where(at(signalContribution, chain));
  await tx.delete(environmentSignal).where(at(environmentSignal, chain));
  await tx.delete(principal).where(at(principal, chain));
  await tx.delete(agent).where(at(agent, chain));
  await tx.delete(evidenceLink).where(at(evidenceLink, chain));
  await tx.delete(normalizeSkipped).where(at(normalizeSkipped, chain));
  await tx
    .update(normalizeCursor)
    .set({
      lastSeq: 0,
      updatedAt: new Date(),
      attempts: 0,
      lastError: null,
      failedAt: null,
      retryAt: null,
    })
    .where(at(normalizeCursor, chain));
}

/** Locks the cursor, clears the derived rows and zeroes the cursor, in the open transaction. */
export async function resetChainIn(
  tx: TenantTx,
  chain: LedgerContext,
): Promise<void> {
  await lockChainCursor(tx, chain);
  await clearDerived(tx, chain);
}

/**
 * Locks the cursor row of the chain (blocking, creating it if missing): the lock the runner holds
 * for a whole batch. Whoever edits the derived rows of a chain by hand takes it first.
 */
export async function lockChainCursor(
  tx: TenantTx,
  chain: LedgerContext,
): Promise<void> {
  await tx
    .insert(normalizeCursor)
    .values({
      tenantId: chain.tenantId,
      projectId: chain.projectId,
      environmentId: chain.environmentId,
    })
    .onConflictDoNothing();
  await tx
    .select({ lastSeq: normalizeCursor.lastSeq })
    .from(normalizeCursor)
    .where(at(normalizeCursor, chain))
    .for("update");
}

/** One transaction scoped to the project: {@link resetChainIn}. */
export function resetNormalization(chain: LedgerContext): Promise<void> {
  return withTenant(chain, (tx) => resetChainIn(tx, chain), {
    projectId: chain.projectId,
  });
}
