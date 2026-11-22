import { and, asc, eq } from "drizzle-orm";
import {
  turnParamsSchema,
  type ToolCallView,
  type TurnDetail,
} from "#shared/agent-read";
import {
  agent,
  contextItem,
  principal,
  toolCall,
  turn,
} from "../../../../db/schema";

/** One turn with its tool calls and the context items they returned. */
export default defineEventHandler(async (event): Promise<TurnDetail> => {
  const ctx = await requirePermission(event, { environment: ["read"] });
  const { environmentId, turnId } = await getValidatedRouterParams(
    event,
    turnParamsSchema.parse,
  );
  const projectId = await requireEnvironmentProject(ctx, environmentId);
  const found = await withTenant(
    ctx,
    async (tx) => {
      const [row] = await tx
        .select({
          turn,
          agentId: agent.id,
          serviceName: agent.serviceName,
          agentName: agent.name,
          principalRef: principal.userRef,
        })
        .from(turn)
        .leftJoin(agent, eq(agent.id, turn.agentId))
        .leftJoin(principal, eq(principal.id, turn.principalId))
        .where(
          and(
            eq(turn.tenantId, ctx.tenantId),
            eq(turn.projectId, projectId),
            eq(turn.environmentId, environmentId),
            eq(turn.id, turnId),
          ),
        );
      if (!row) return null;
      const calls = await tx
        .select()
        .from(toolCall)
        .where(eq(toolCall.turnId, turnId))
        .orderBy(asc(toolCall.id));
      const items = await tx
        .select({ item: contextItem, toolCallId: contextItem.toolCallId })
        .from(contextItem)
        .innerJoin(toolCall, eq(toolCall.id, contextItem.toolCallId))
        .where(eq(toolCall.turnId, turnId))
        .orderBy(asc(contextItem.toolCallId), asc(contextItem.rank));
      return { row, calls, items };
    },
    { projectId },
  );
  if (found === null) {
    throw createError({ statusCode: 404, statusMessage: "Turn not found" });
  }
  const { row, calls, items } = found;
  const toolCalls: ToolCallView[] = calls.map((c) => ({
    id: c.id,
    toolName: c.toolName,
    side: c.side,
    kind: c.kind,
    status: c.status,
    pairId: c.pairId,
    contextItems: items
      .filter((i) => i.toolCallId === c.id)
      .map(({ item }) => ({
        rank: item.rank,
        kind: item.kind,
        ref: item.itemRef,
        score: item.score,
        declaredC1: item.declaredC1 ?? null,
        hasContentHash: item.contentHash !== null,
      })),
  }));
  return {
    ...toTurnSummary(row.turn),
    agent:
      row.agentId === null || row.serviceName === null
        ? null
        : {
            id: row.agentId,
            serviceName: row.serviceName,
            name: row.agentName,
          },
    principalRef: row.principalRef,
    closed: row.turn.closed,
    toolCalls,
  };
});
