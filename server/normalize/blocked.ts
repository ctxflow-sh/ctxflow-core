import { sql } from "drizzle-orm";
import { useDb } from "../utils/db";

/** A chain that needs attention: failing, or with events given up on (`normalize_skipped`). */
export interface BlockedChain {
  tenantId: string;
  projectId: string;
  environmentId: string;
  /** Consecutive failed runs at the cursor; 0 when only skipped events remain. */
  attempts: number;
  /** Error name and Postgres code of the last failure; never a message or payload. */
  lastError: string | null;
  failedAt: Date | null;
  retryAt: Date | null;
  /** Ledger events not yet normalized (head minus cursor). */
  lag: number;
  /** Events in the dead letter table. */
  skipped: number;
}

/**
 * Chains with failures or skipped events, across tenants, from `ctxflow_blocked_chains`
 * (migration 0010: a function owned by a BYPASSRLS role that returns keys and counters only).
 */
export async function listBlockedChains(limit = 100): Promise<BlockedChain[]> {
  const rows = await useDb().execute<{
    tenant_id: string;
    project_id: string;
    environment_id: string;
    attempts: number;
    last_error: string | null;
    failed_at: Date | null;
    retry_at: Date | null;
    lag: string;
    skipped: string;
  }>(sql`select * from ctxflow_blocked_chains(${limit})`);
  return rows.map((r) => ({
    tenantId: r.tenant_id,
    projectId: r.project_id,
    environmentId: r.environment_id,
    attempts: r.attempts,
    lastError: r.last_error,
    failedAt: r.failed_at,
    retryAt: r.retry_at,
    lag: Number(r.lag),
    skipped: Number(r.skipped),
  }));
}
