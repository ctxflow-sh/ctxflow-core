import { and, count, desc, eq, or, lt, sql } from "drizzle-orm";
import {
  environmentParamsSchema,
  pageQuerySchema,
  type ConversationSummary,
  type Page,
} from "#shared/agent-read";
import { agent, conversation, principal, turn } from "../../../../db/schema";

/** Conversations of an environment, newest first (keyset on first_seen, id). */
export default defineEventHandler(
  async (event): Promise<Page<ConversationSummary>> => {
    const ctx = await requirePermission(event, { environment: ["read"] });
    const { environmentId } = await getValidatedRouterParams(
      event,
      environmentParamsSchema.parse,
    );
    const { limit, cursor } = await getValidatedQuery(
      event,
      pageQuerySchema.parse,
    );
    const projectId = await requireEnvironmentProject(ctx, environmentId);
    const after = cursor === undefined ? null : decodeCursor(cursor);
    const rows = await withTenant(
      ctx,
      (tx) =>
        tx
          .select({
            id: conversation.id,
            key: conversation.conversationKey,
            firstSeen: conversation.firstSeen,
            lastSeen: conversation.lastSeen,
            agentId: agent.id,
            serviceName: agent.serviceName,
            agentName: agent.name,
            principalRef: principal.userRef,
            turnCount: count(turn.id),
          })
          .from(conversation)
          .leftJoin(agent, eq(agent.id, conversation.agentId))
          .leftJoin(principal, eq(principal.id, conversation.principalId))
          .leftJoin(turn, eq(turn.conversationId, conversation.id))
          .where(
            and(
              eq(conversation.tenantId, ctx.tenantId),
              eq(conversation.projectId, projectId),
              eq(conversation.environmentId, environmentId),
              after?.time
                ? or(
                    lt(conversation.firstSeen, after.time),
                    and(
                      eq(conversation.firstSeen, after.time),
                      lt(conversation.id, after.id),
                    ),
                  )
                : sql`true`,
            ),
          )
          .groupBy(conversation.id, agent.id, principal.id)
          .orderBy(desc(conversation.firstSeen), desc(conversation.id))
          .limit(limit + 1),
      { projectId },
    );
    const page = rows.slice(0, limit);
    const last = page.at(-1);
    return {
      items: page.map((r) => ({
        id: r.id,
        key: r.key,
        agent:
          r.agentId === null || r.serviceName === null
            ? null
            : { id: r.agentId, serviceName: r.serviceName, name: r.agentName },
        principalRef: r.principalRef,
        firstSeen: r.firstSeen.toISOString(),
        lastSeen: r.lastSeen.toISOString(),
        turnCount: r.turnCount,
      })),
      nextCursor:
        rows.length > limit && last
          ? encodeCursor(last.firstSeen, last.id)
          : null,
    };
  },
);
