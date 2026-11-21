/**
 * Reset of the derived data of one chain (P6): deletes every canonical row of the environment and
 * zeroes its cursor, so the next run rebuilds it from the ledger. Use it after bumping an
 * adapter version or fixing an adapter (derived rows keep the version that wrote them), or to
 * clear a chain stuck on a deterministic failure once the cause is fixed. The ledger is not touched.
 */
import { and, eq } from "drizzle-orm";
import type { PgColumn } from "drizzle-orm/pg-core";
import {
  agent,
  contextItem,
  conversation,
  environmentSignal,
  normalizeCursor,
  principal,
  toolCall,
  turn,
} from "../db/schema";
import type { LedgerContext } from "../ledger";
import { withTenant } from "../utils/tenant";

/** One transaction; children first (the composite FKs forbid deleting a referenced parent). */
export function resetNormalization(chain: LedgerContext): Promise<void> {
  const at = (t: {
    tenantId: PgColumn;
    projectId: PgColumn;
    environmentId: PgColumn;
  }) =>
    and(
      eq(t.tenantId, chain.tenantId),
      eq(t.projectId, chain.projectId),
      eq(t.environmentId, chain.environmentId),
    );
  return withTenant(
    chain,
    async (tx) => {
      await tx.delete(contextItem).where(at(contextItem));
      await tx.delete(toolCall).where(at(toolCall));
      await tx.delete(turn).where(at(turn));
      await tx.delete(conversation).where(at(conversation));
      await tx.delete(environmentSignal).where(at(environmentSignal));
      await tx.delete(principal).where(at(principal));
      await tx.delete(agent).where(at(agent));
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
        .where(at(normalizeCursor));
    },
    { projectId: chain.projectId },
  );
}
