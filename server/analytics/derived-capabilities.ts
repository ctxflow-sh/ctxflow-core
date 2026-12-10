/**
 * Capabilities with no S-signal of their own (`DERIVED_CAPABILITIES`): whether the environment has
 * calls, record reads or record writes, and the time of the latest one. Each is one bounded read
 * (the newest span of its kind) under the caller's tenant
 * transaction. Pure function of the database.
 */
import { sql, type SQL } from "drizzle-orm";
import {
  DERIVED_CAPABILITIES,
  DERIVED_CAPABILITY_IDS,
  type DerivedCapability,
  type DerivedCapabilityId,
} from "#shared/capabilities";
import type { LedgerContext } from "../ledger";
import type { TenantTx } from "../utils/tenant";

/** The result of one read: whether there is a row, and the time of the latest one when it has one. */
interface Seen {
  present: boolean;
  lastSeen: Date | null;
}

/**
 * The newest span (by receipt, the order of the span indexes) of the environment that matches
 * `where`, and its event time (start, else end, else receipt). A `limit 1` probe, never an
 * aggregate over the environment.
 */
async function newestSpan(
  tx: TenantTx,
  chain: LedgerContext,
  where: SQL,
): Promise<Seen> {
  const [row] = await tx.execute<{ at: string | Date }>(sql`
    select coalesce(s.started_at, s.ended_at, s.received_at) as at
    from span s
    where s.tenant_id = ${chain.tenantId} and s.project_id = ${chain.projectId}
      and s.environment_id = ${chain.environmentId} and ${where}
    order by s.received_at desc limit 1`);
  return row === undefined
    ? { present: false, lastSeen: null }
    : { present: true, lastSeen: new Date(row.at) };
}

/** Latest call (HTTP, database or MCP), turn or not. */
const callsSeen = (tx: TenantTx, chain: LedgerContext): Promise<Seen> =>
  newestSpan(tx, chain, sql`s.app_protocol is not null`);

/** Newest tool span that returned a `record` item. */
const recordReadsSeen = (tx: TenantTx, chain: LedgerContext): Promise<Seen> =>
  newestSpan(
    tx,
    chain,
    sql`(s.tool_name is not null or s.tool_kind is not null) and exists (
      select 1 from span_document d where d.span_id = s.id and d.kind = 'record')`,
  );

/** Newest successful `data.write` span that wrote records (`step_kind` index). */
const recordWritesSeen = (tx: TenantTx, chain: LedgerContext): Promise<Seen> =>
  newestSpan(
    tx,
    chain,
    sql`s.step_kind = 'data-write' and s.status <> 'error' and exists (
      select 1 from span_artifact_ref r where r.span_id = s.id
        and r.artifact_kind = 'record' and r.direction = 'output')`,
  );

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
