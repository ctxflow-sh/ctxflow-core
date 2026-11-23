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
  const projectId = await requireEnvironmentProject(ctx, environmentId);
  return withTenant(
    ctx,
    (tx) =>
      tx
        .select({
          id: agent.id,
          serviceName: agent.serviceName,
          name: agent.name,
        })
        .from(agent)
        .where(
          and(
            eq(agent.tenantId, ctx.tenantId),
            eq(agent.projectId, projectId),
            eq(agent.environmentId, environmentId),
          ),
        )
        .orderBy(asc(agent.serviceName), asc(agent.id))
        .limit(MAX_AGENTS),
    { projectId },
  );
});
