import { sql } from "drizzle-orm";
import { z } from "zod";
import { environmentParamsSchema, type AgentRef } from "#shared/agent-read";
import { RANGE_ORDER_ISSUE, rangeFields, rangeOrdered } from "#shared/metrics";
import { agentRefOf } from "../../../analytics/slice";

/** Most agents one environment lists; an environment has a handful. */
const MAX_AGENTS = 500;

/** Days back from now the list covers when the query has no `from`: the list narrows by time first. */
const DEFAULT_WINDOW_DAYS = 30;

const querySchema = z
  .object(rangeFields)
  .refine(rangeOrdered, RANGE_ORDER_ISSUE);

/**
 * Agents seen in a window (the options of the `agent` filter of the read API), by name: the
 * distinct agent id (`agent_name`, else `agent_key`) of the turn spans received in `[from, to)`; `from` defaults to
 * {@link DEFAULT_WINDOW_DAYS} days ago, `to` to open. An agent span under another agent or a tool
 * span is a sub-agent, not a turn (rule P3 of `labelTrace`), so it makes no agent of its own.
 */
export default defineEventHandler(async (event): Promise<AgentRef[]> => {
  const ctx = await requirePermission(event, { environment: ["read"] });
  const { environmentId } = await getValidatedRouterParams(
    event,
    environmentParamsSchema.parse,
  );
  const query = await getValidatedQuery(event, querySchema.parse);
  const from =
    query.from ?? new Date(Date.now() - DEFAULT_WINDOW_DAYS * 86_400_000);
  return withEnvironment(ctx, environmentId, async (tx, chain) => {
    const to =
      query.to === undefined
        ? sql``
        : sql` and s.received_at < ${query.to}::timestamptz`;
    const rows = await tx.execute<{
      id: string;
      serviceName: string | null;
      name: string | null;
    }>(
      sql`select coalesce(s.agent_name, s.agent_key) as id, min(s.service_name) as "serviceName", min(s.agent_name) as name
        from span s
        where s.tenant_id = ${chain.tenantId} and s.project_id = ${chain.projectId} and s.environment_id = ${chain.environmentId}
          and s.received_at >= ${new Date(from).toISOString()}::timestamptz${to}
          and s.turn_kind = 'agent' and coalesce(s.agent_name, s.agent_key) is not null
          and not exists (
            select 1 from span p
            where p.tenant_id = s.tenant_id and p.project_id = s.project_id and p.environment_id = s.environment_id
              and p.trace_id = s.trace_id and p.span_id = s.parent_span_id
              and (p.turn_kind = 'agent' or p.tool_name is not null or p.tool_kind is not null))
        group by 1
        order by 1
        limit ${MAX_AGENTS}`,
    );
    return rows.map((r) => agentRefOf(r.id, r.serviceName, r.name));
  });
});
