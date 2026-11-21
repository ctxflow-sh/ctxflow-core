/**
 * Normalizer (M06 T2): turns the evidence ledger into canonical entities. Runs after every
 * append (`requestNormalize`, not awaited by the OTLP response) and from a periodic sweep
 * (`server/tasks/normalize.ts`) that picks up whatever is pending. No bus: Postgres only
 * (ADR-007); the cursor row per chain is the queue.
 */
import { and, eq, gt, isNull, or } from "drizzle-orm";
import {
  evidenceChainHead,
  normalizeCursor,
  organization,
  project,
} from "../db/schema";
import type { LedgerContext } from "../ledger";
import { describeError } from "../utils/db-errors";
import { useDb } from "../utils/db";
import { withTenant } from "../utils/tenant";
import { normalizeChain } from "./runner";

export {
  defaultRegistry,
  normalizeChain,
  type NormalizeOptions,
  type NormalizeResult,
} from "./runner";
export { AdapterRegistry, detectDialects } from "./registry";
export type { Adapter, AdapterInput, Entities } from "./types";

const chainId = (c: LedgerContext) =>
  `${c.tenantId}/${c.projectId}/${c.environmentId}`;

/** Chains being normalized by this process; `true` means an append arrived meanwhile. */
const running = new Map<string, boolean>();

/**
 * Hook after a successful append: normalizes the chain in the background and returns at once.
 * Errors are logged without payload (name and Postgres code only); the sweep retries. The map
 * only avoids piling up runs of one chain in this process; correctness comes from the cursor
 * lock, so more than one process is safe.
 */
export function requestNormalize(chain: LedgerContext): void {
  const id = chainId(chain);
  if (running.has(id)) {
    running.set(id, true);
    return;
  }
  running.set(id, false);
  void (async () => {
    try {
      do {
        running.set(id, false);
        await normalizeChain(chain);
      } while (running.get(id) === true);
    } catch (error) {
      console.error(`normalize: chain run failed (${describeError(error)})`);
    } finally {
      running.delete(id);
    }
  })();
}

/**
 * Normalizes every chain whose ledger head is ahead of its cursor. Walks organization, project
 * and chain heads through `withTenant` (RLS needs tenant and project), so it needs no role that
 * bypasses row-level security. Returns the number of chains it normalized.
 */
export async function sweepPending(): Promise<number> {
  let chains = 0;
  const tenants = await useDb()
    .select({ id: organization.id })
    .from(organization);
  for (const tenant of tenants) {
    try {
      const projects = await withTenant({ tenantId: tenant.id }, (tx) =>
        tx.select({ id: project.id }).from(project),
      );
      for (const p of projects) {
        const pending = await withTenant(
          { tenantId: tenant.id },
          (tx) =>
            tx
              .select({ environmentId: evidenceChainHead.environmentId })
              .from(evidenceChainHead)
              .leftJoin(
                normalizeCursor,
                and(
                  eq(normalizeCursor.tenantId, evidenceChainHead.tenantId),
                  eq(normalizeCursor.projectId, evidenceChainHead.projectId),
                  eq(
                    normalizeCursor.environmentId,
                    evidenceChainHead.environmentId,
                  ),
                ),
              )
              .where(
                or(
                  isNull(normalizeCursor.lastSeq),
                  gt(evidenceChainHead.seq, normalizeCursor.lastSeq),
                ),
              ),
          { projectId: p.id },
        );
        for (const row of pending) {
          await normalizeChain({
            tenantId: tenant.id,
            projectId: p.id,
            environmentId: row.environmentId,
          });
          chains += 1;
        }
      }
    } catch (error) {
      console.error(
        `normalize: sweep of a tenant failed (${describeError(error)})`,
      );
    }
  }
  return chains;
}
