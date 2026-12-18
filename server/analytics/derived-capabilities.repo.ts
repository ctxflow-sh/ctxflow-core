/**
 * Capabilities with no S-signal of their own (`DERIVED_CAPABILITIES`): whether the environment has
 * calls, record reads or record writes, and the time of the latest one. Each is one bounded read
 * (the newest span of its kind among the newest {@link RECENT_SPANS} spans, so "absent" means "not
 * seen recently") under the caller's tenant transaction. Pure function of the database.
 */
import { atOrAfterFloor } from "../db/ledger-floor";
import { sql, type SQL } from "drizzle-orm";
import {
  DERIVED_CAPABILITIES,
  DERIVED_CAPABILITY_IDS,
  type DerivedCapability,
  type DerivedCapabilityId,
} from "#shared/capabilities";
import type { LedgerContext } from "../ledger";
import { activityPredicate } from "../trace/trace.repo";
import { dbOf, type Tx } from "../utils/tenant";

/** The result of one read: whether there is a row, and the time of the latest one when it has one. */
interface Seen {
  present: boolean;
  lastSeen: Date | null;
}

/** How many of the newest spans a recent-window probe looks at. */
const RECENT_SPANS = 5000;

/**
 * The newest span of the environment that matches `where` among its newest {@link RECENT_SPANS}
 * spans (all spans, or only the activity spans when `activityOnly`), and its event time (start,
 * else end, else receipt). The window is read in receipt order through an index (`span_received_desc_idx`,
 * `span_activity_received_idx`) and `where` runs over those rows only, so an environment with no
 * match costs one bounded read, never a scan of the environment. "Absent" therefore means "not
 * seen in the newest {@link RECENT_SPANS} spans", not "never seen".
 */
async function newestSpan(
  tx: Tx,
  chain: LedgerContext,
  where: SQL,
  activityOnly = false,
): Promise<Seen> {
  const [row] = await dbOf(tx).execute<{ at: string | Date }>(sql`
    select coalesce(w.started_at, w.ended_at, w.received_at) as at
    from (
      select s.id, s.started_at, s.ended_at, s.received_at, s.app_protocol, s.tool_name, s.tool_kind
      from span s
      where s.tenant_id = ${chain.tenantId} and s.project_id = ${chain.projectId}
        and s.environment_id = ${chain.environmentId} and ${atOrAfterFloor("s", chain)}
        ${activityOnly ? sql`and ${activityPredicate}` : sql``}
      order by s.received_at desc limit ${RECENT_SPANS}) w
    where ${where}
    order by w.received_at desc limit 1`);
  return row === undefined
    ? { present: false, lastSeen: null }
    : { present: true, lastSeen: new Date(row.at) };
}

/** Latest call (HTTP, database or MCP), turn or not, among the newest spans. */
const callsSeen = (tx: Tx, chain: LedgerContext): Promise<Seen> =>
  newestSpan(tx, chain, sql`w.app_protocol is not null`);

/** Newest tool span that returned a `record` item, among the newest activity spans. */
const recordReadsSeen = (tx: Tx, chain: LedgerContext): Promise<Seen> =>
  newestSpan(
    tx,
    chain,
    sql`(w.tool_name is not null or w.tool_kind is not null) and exists (
      select 1 from span_document d where d.span_id = w.id and d.kind = 'record')`,
    true,
  );

/** Newest successful `data.write` span that wrote records (`step_kind` index). */
const recordWritesSeen = async (
  tx: Tx,
  chain: LedgerContext,
): Promise<Seen> => {
  const [row] = await dbOf(tx).execute<{ at: string | Date }>(sql`
    select coalesce(s.started_at, s.ended_at, s.received_at) as at
    from span s
    where s.tenant_id = ${chain.tenantId} and s.project_id = ${chain.projectId}
      and s.environment_id = ${chain.environmentId} and ${atOrAfterFloor("s", chain)}
      and s.step_kind = 'data-write' and s.status <> 'error' and exists (
        select 1 from span_artifact_ref r where r.span_id = s.id
          and r.artifact_kind = 'record' and r.direction = 'output')
    order by s.received_at desc limit 1`);
  return row === undefined
    ? { present: false, lastSeen: null }
    : { present: true, lastSeen: new Date(row.at) };
};

/** Calls, record reads and record writes of the environment, in the order of the catalog. */
export async function derivedCapabilities(
  tx: Tx,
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
