import { and, asc, eq, gt, or, sql } from "drizzle-orm";
import {
  conversationParamsSchema,
  pageQuerySchema,
  type Page,
  type TurnSummary,
} from "#shared/agent-read";
import { conversation, turn } from "../../../../../db/schema";
import {
  conversationOmissionKinds,
  omissionCountsOf,
  turnOmissionCounts,
} from "../../../../../analytics/omissions";
import { presentSignals } from "../../../../../analytics/metrics";

const EPOCH = new Date(0);
const startedKey = sql`coalesce(${turn.startedAt}, ${EPOCH.toISOString()}::timestamptz)`;

/** Turns of a conversation in time order (keyset on started_at, id). */
export default defineEventHandler(async (event): Promise<Page<TurnSummary>> => {
  const ctx = await requirePermission(event, { environment: ["read"] });
  const { environmentId, conversationId } = await getValidatedRouterParams(
    event,
    conversationParamsSchema.parse,
  );
  const { limit, cursor } = await getValidatedQuery(
    event,
    pageQuerySchema.parse,
  );
  const projectId = await requireEnvironmentProject(ctx, environmentId);
  const after = cursor === undefined ? null : decodeCursor(cursor, false);
  const scope = and(
    eq(turn.tenantId, ctx.tenantId),
    eq(turn.projectId, projectId),
    eq(turn.environmentId, environmentId),
    eq(turn.conversationId, conversationId),
  );
  const found = await withTenant(
    ctx,
    async (tx) => {
      const [conv] = await tx
        .select({ id: conversation.id })
        .from(conversation)
        .where(
          and(
            eq(conversation.tenantId, ctx.tenantId),
            eq(conversation.projectId, projectId),
            eq(conversation.environmentId, environmentId),
            eq(conversation.id, conversationId),
          ),
        );
      if (!conv) return null;
      const rows = await tx
        .select()
        .from(turn)
        .where(
          and(
            scope,
            after
              ? or(
                  sql`${startedKey} > ${(after.time ?? EPOCH).toISOString()}::timestamptz`,
                  and(
                    sql`${startedKey} = ${(after.time ?? EPOCH).toISOString()}::timestamptz`,
                    gt(turn.id, after.id),
                  ),
                )
              : sql`true`,
          ),
        )
        .orderBy(asc(startedKey), asc(turn.id))
        .limit(limit + 1);
      // Same kinds as the conversation list, so the icons of a conversation add up to its tabs.
      const chain = { tenantId: ctx.tenantId, projectId, environmentId };
      const { available } = await conversationOmissionKinds(
        tx,
        chain,
        await presentSignals(tx, chain),
      );
      const counts = await turnOmissionCounts(
        tx,
        chain,
        rows.slice(0, limit).map((r) => r.id),
        available,
      );
      return { rows, counts, available: new Set(available) };
    },
    { projectId },
  );
  if (found === null) {
    throw createError({
      statusCode: 404,
      statusMessage: "Conversation not found",
    });
  }
  const page = found.rows.slice(0, limit);
  const last = page.at(-1);
  return {
    items: page.map((r) =>
      toTurnSummary(
        r,
        omissionCountsOf(found.available, found.counts.get(r.id)),
      ),
    ),
    nextCursor:
      found.rows.length > limit && last
        ? encodeCursor(last.startedAt, last.id)
        : null,
  };
});
