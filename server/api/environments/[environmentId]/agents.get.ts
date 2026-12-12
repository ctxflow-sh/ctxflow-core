import { sql } from "drizzle-orm";
import { z } from "zod";
import { environmentParamsSchema, type AgentRef } from "#shared/agent-read";
import { RANGE_ORDER_ISSUE, rangeFields, rangeOrdered } from "#shared/metrics";
import {
  agentIdSql,
  agentRefOf,
  agentTurnSpan,
} from "../../../analytics/slice";

/** Most agents one environment lists; an environment has a handful. */
const MAX_AGENTS = 500;

const querySchema = z
  .object(rangeFields)
  .refine(rangeOrdered, RANGE_ORDER_ISSUE);

/**
 * Agents seen in a window (the options of the `agent` filter of the read API), by name: the
 * distinct agent id (`agent_name`, else `agent_key`) of the turn spans received in `[from, to)`. An agent span under another agent or a tool
 * span is a sub-agent, not a turn (the one-hop sub-agent rule of `labelTrace`): `agentTurnSpan` holds that rule.
 */
export default defineEventHandler(async (event): Promise<AgentRef[]> => {
  const ctx = await requirePermission(event, { environment: ["read"] });
  const { environmentId } = await getValidatedRouterParams(
    event,
    environmentParamsSchema.parse,
  );
  const query = await getValidatedQuery(event, querySchema.parse);
  return withEnvironment(ctx, environmentId, async (tx, chain) => {
    const rows = await tx.execute<{
      id: string;
      serviceName: string | null;
      name: string | null;
    }>(
      sql`select ${agentIdSql("s")} as id, min(s.service_name) as "serviceName", min(s.agent_name) as name
        from span s
        where s.tenant_id = ${chain.tenantId} and s.project_id = ${chain.projectId} and s.environment_id = ${chain.environmentId}
          and s.received_at >= ${query.from}::timestamptz and s.received_at < ${query.to}::timestamptz
          and ${agentTurnSpan("s")} and ${agentIdSql("s")} is not null
        group by 1
        order by 1
        limit ${MAX_AGENTS}`,
    );
    return rows.map((r) => agentRefOf(r.id, r.serviceName, r.name));
  });
});
