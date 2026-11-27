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
  const after = cursor === undefined ? null : decodeCursor(cursor, false);
  const found = await withEnvironment(ctx, environmentId, async (tx, chain) => {
    const scope = and(
      eq(turn.tenantId, chain.tenantId),
      eq(turn.projectId, chain.projectId),
      eq(turn.environmentId, chain.environmentId),
      eq(turn.conversationId, conversationId),
    );
    // The existence check, the page and the signals are independent reads: queued together.
    const convQuery = tx
      .select({ id: conversation.id })
      .from(conversation)
      .where(
        and(
          eq(conversation.tenantId, chain.tenantId),
          eq(conversation.projectId, chain.projectId),
          eq(conversation.environmentId, chain.environmentId),
          eq(conversation.id, conversationId),
        ),
      );
    const rowsQuery = tx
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
    const [[conv], rows, { available }] = await Promise.all([
      convQuery,
      rowsQuery,
      conversationOmissionKinds(tx, chain),
    ]);
    if (!conv) return null;
    // Same kinds as the conversation list, so the icons of a conversation add up to its tabs.
    const counts = await turnOmissionCounts(
      tx,
      chain,
      rows.slice(0, limit).map((r) => r.id),
      available,
    );
    return { rows, counts, available: new Set(available) };
  });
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
