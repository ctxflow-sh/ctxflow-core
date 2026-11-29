import { and, asc, eq, lte, sql } from "drizzle-orm";
import {
  MAX_ITEMS_PER_CALL,
  turnParamsSchema,
  type ContextItemView,
  type ToolCallView,
  type TurnDetail,
} from "#shared/agent-read";
import {
  agent,
  contextItem,
  conversation,
  principal,
  toolCall,
  turn,
} from "../../../../db/schema";
import { inChain } from "../../../../analytics/slice";
import { itemLineages } from "../../../../analytics/lineage";
import {
  conversationOmissionKinds,
  omissionCountsOf,
  turnOmissions,
} from "../../../../analytics/omissions";
import { OMISSION_KINDS, type OmissionKind } from "#shared/omissions";
import { turnUsage } from "../../../../analytics/usage";
import { conversationContext } from "../../../../analytics/turn-context";

/** One turn with its tool calls and the context items they returned. */
export default defineEventHandler(async (event): Promise<TurnDetail> => {
  const ctx = await requirePermission(event, { environment: ["read"] });
  const { environmentId, turnId } = await getValidatedRouterParams(
    event,
    turnParamsSchema.parse,
  );
  const found = await withEnvironment(
    ctx,
    environmentId,
    async (tx, chain) => {
      // Stage 1: everything that needs only the turn id, queued together on the transaction's
      // connection (postgres.js pipelines them: one round trip for the lot). The calls, items,
      // omissions and usage of a turn that does not exist come back empty and are dropped.
      const rowQuery = tx
        .select({
          turn,
          agentId: agent.id,
          serviceName: agent.serviceName,
          agentName: agent.name,
          principalRef: principal.userRef,
          conversationKey: conversation.conversationKey,
        })
        .from(turn)
        .leftJoin(conversation, eq(conversation.id, turn.conversationId))
        .leftJoin(agent, eq(agent.id, turn.agentId))
        .leftJoin(principal, eq(principal.id, turn.principalId))
        .where(and(...inChain(turn, chain), eq(turn.id, turnId)));
      const callsQuery = tx
        .select()
        .from(toolCall)
        .where(eq(toolCall.turnId, turnId))
        // Time order: the start of the span (milliseconds), then the order the spans arrived in
        // (same millisecond: spans reach the ledger as they end), then the row id.
        .orderBy(
          sql`${toolCall.startedAt} asc nulls last`,
          sql`${toolCall.evidenceIds}[1] asc`,
          asc(toolCall.id),
        );
      // The first MAX + 1 items of each call by rank: the extra row only signals truncation.
      const ranked = tx
        .select({
          id: contextItem.id,
          pos: sql<number>`row_number() over (partition by ${contextItem.toolCallId} order by ${contextItem.rank}, ${contextItem.id})`.as(
            "pos",
          ),
        })
        .from(contextItem)
        .innerJoin(toolCall, eq(toolCall.id, contextItem.toolCallId))
        .where(eq(toolCall.turnId, turnId))
        .as("ranked");
      const itemsQuery = tx
        .select({ item: contextItem })
        .from(contextItem)
        .innerJoin(ranked, eq(ranked.id, contextItem.id))
        .where(lte(ranked.pos, MAX_ITEMS_PER_CALL + 1))
        .orderBy(
          asc(contextItem.toolCallId),
          asc(contextItem.rank),
          asc(contextItem.id),
        );
      const [[row], calls, items, { omissions, unavailable }, usage] =
        await Promise.all([
          rowQuery,
          callsQuery,
          itemsQuery,
          turnOmissions(tx, chain, turnId),
          turnUsage(tx, chain, turnId),
          // Warms the memo the conversation context reads next.
          conversationOmissionKinds(tx, chain),
        ]);
      if (!row) return null;
      // Stage 2: the lineage of the items the response keeps (the first MAX per call), at
      // request time, and the conversation context, which needs the turn row.
      const perCall = new Map<number, number>();
      const kept = items.filter(({ item }) => {
        const n = (perCall.get(item.toolCallId) ?? 0) + 1;
        perCall.set(item.toolCallId, n);
        return n <= MAX_ITEMS_PER_CALL;
      });
      const [lineage, context] = await Promise.all([
        itemLineages(
          tx,
          chain,
          turnId,
          kept.map(({ item }) => item.id),
        ),
        row.turn.conversationId === null
          ? null
          : conversationContext(tx, chain, {
              id: row.turn.id,
              conversationId: row.turn.conversationId,
              startedAt: row.turn.startedAt,
            }),
      ]);
      return {
        row,
        calls,
        items,
        omissions,
        unavailable,
        usage,
        lineage,
        context,
      };
    },
    { snapshot: true },
  );
  if (found === null) {
    throw createError({ statusCode: 404, statusMessage: "Turn not found" });
  }
  const { row, calls, items, omissions, unavailable, usage, lineage, context } =
    found;
  const byCall = new Map<number, ContextItemView[]>();
  const truncated = new Set<number>();
  for (const { item } of items) {
    const list = byCall.get(item.toolCallId) ?? [];
    if (list.length >= MAX_ITEMS_PER_CALL) {
      truncated.add(item.toolCallId);
      continue;
    }
    const itemLineage = lineage.get(item.id);
    if (itemLineage === undefined) {
      throw new Error(`turn ${turnId}: no lineage for context item ${item.id}`);
    }
    list.push({
      rank: item.rank,
      kind: item.kind,
      ref: item.itemRef,
      score: item.score,
      declaredC1: item.declaredC1 ?? null,
      hasContentHash: item.contentHash !== null,
      lineage: itemLineage,
    });
    byCall.set(item.toolCallId, list);
  }
  const unavailableKinds = new Set(unavailable.map((u) => u.kind));
  const counts = omissionCountsOf(
    new Set(OMISSION_KINDS.filter((k) => !unavailableKinds.has(k))),
    // Low-confidence omissions are listed in `omissions` but never counted (see `countedOmission`).
    omissions
      .filter((o) => o.confidence === "high")
      .reduce(
        (m, o) => m.set(o.kind, (m.get(o.kind) ?? 0) + 1),
        new Map<OmissionKind, number>(),
      ),
  );
  const toolCalls: ToolCallView[] = calls.map((c) => ({
    id: c.id,
    toolName: c.toolName,
    side: c.side,
    kind: c.kind,
    status: c.status,
    pairId: c.pairId,
    startedAt: c.startedAt?.toISOString() ?? null,
    endedAt: c.endedAt?.toISOString() ?? null,
    contextItems: byCall.get(c.id) ?? [],
    contextItemsTruncated: truncated.has(c.id),
  }));
  return {
    ...toTurnSummary(row.turn, counts),
    conversationKey: row.conversationKey,
    conversation: context,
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
    omissions,
    unavailableOmissions: unavailable,
    usage,
  };
});
