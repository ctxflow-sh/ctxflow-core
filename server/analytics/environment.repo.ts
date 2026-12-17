/**
 * Reads of the environment itself: its status, the inputs of its capability list and the agents
 * that ran in a window.
 */
import { atOrAfterFloor } from "../db/ledger-floor";
import { and, eq, sql } from "drizzle-orm";
import type { AgentRef } from "#shared/agent-read";
import { environment } from "../db/schema";
import type { LedgerContext } from "../ledger";
import { readEnvironmentStatuses } from "../environments/environments.repo";
import type { TenantContext } from "../utils/tenant-context";
import { dbOf, type Tx } from "../utils/tenant";
import { derivedCapabilities } from "./derived-capabilities.repo";
import { signalRows } from "./metrics.repo";
import { agentIdSql, agentRefOf, agentTurnSpan } from "./slice.repo";

/** Most agents one environment lists; an environment has a handful. */
const MAX_AGENTS = 500;

/** The status of the environment `chain` as the caller sees it, or null when it has none. */
export async function readEnvironmentStatus(
  tx: Tx,
  tenant: Pick<TenantContext, "tenantId" | "role">,
  chain: LedgerContext,
) {
  const [row] = await readEnvironmentStatuses(
    dbOf(tx),
    tenant,
    chain.projectId,
    chain.environmentId,
  );
  return row?.status ?? null;
}

/** What the capability list is built from: the signals seen, the ignored attributes and the derived capabilities. */
export async function readCapabilityInputs(tx: Tx, chain: LedgerContext) {
  const db = dbOf(tx);
  // The reads are queued together on the transaction's connection (one round trip).
  const rowsQuery = signalRows(tx, chain);
  const ignoredQuery = db
    .select({ ignored: environment.ignoredAttributes })
    .from(environment)
    .where(
      and(
        eq(environment.tenantId, chain.tenantId),
        eq(environment.id, chain.environmentId),
      ),
    );
  const [rows, ignored, derived] = await Promise.all([
    rowsQuery,
    ignoredQuery,
    derivedCapabilities(tx, chain),
  ]);
  return { rows, ignored: ignored[0]?.ignored, derived };
}

/** The agents with a turn span received in the window `[from, to)`, by id. */
export async function listAgents(
  tx: Tx,
  chain: LedgerContext,
  window: { from: string; to: string },
): Promise<AgentRef[]> {
  const rows = await dbOf(tx).execute<{
    id: string;
    serviceName: string | null;
    name: string | null;
  }>(
    sql`select ${agentIdSql("s")} as id, min(s.service_name) as "serviceName", min(s.agent_name) as name
        from span s
        where s.tenant_id = ${chain.tenantId} and s.project_id = ${chain.projectId} and s.environment_id = ${chain.environmentId} and ${atOrAfterFloor("s", chain)}
          and s.received_at >= ${window.from}::timestamptz and s.received_at < ${window.to}::timestamptz
          and ${agentTurnSpan("s")} and ${agentIdSql("s")} is not null
        group by 1
        order by 1
        limit ${MAX_AGENTS}`,
  );
  return rows.map((r) => agentRefOf(r.id, r.serviceName, r.name));
}
