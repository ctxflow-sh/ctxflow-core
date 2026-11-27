import { and, asc, eq } from "drizzle-orm";
import { environmentParamsSchema, type AgentRef } from "#shared/agent-read";
import { agent } from "../../../db/schema";

/** Most agents one environment lists; an environment has a handful. */
const MAX_AGENTS = 500;

/** Agents of an environment (the options of the `agent` filter of the read API), by service name. */
export default defineEventHandler(async (event): Promise<AgentRef[]> => {
  const ctx = await requirePermission(event, { environment: ["read"] });
  const { environmentId } = await getValidatedRouterParams(
    event,
    environmentParamsSchema.parse,
  );
  return withEnvironment(ctx, environmentId, (tx, chain) =>
    tx
      .select({
        id: agent.id,
        serviceName: agent.serviceName,
        name: agent.name,
      })
      .from(agent)
      .where(
        and(
          eq(agent.tenantId, chain.tenantId),
          eq(agent.projectId, chain.projectId),
          eq(agent.environmentId, chain.environmentId),
        ),
      )
      .orderBy(asc(agent.serviceName), asc(agent.id))
      .limit(MAX_AGENTS),
  );
});
