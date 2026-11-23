/**
 * Conversation list (M08 T3): newest first by (first_seen, id), filtered by agent, user and the
 * first time the conversation was seen. The keyset is the order, so a cursor stays valid with the
 * same filters. A pure function of the database: the caller opens the tenant transaction.
 */
import {
  and,
  desc,
  eq,
  gte,
  inArray,
  lt,
  or,
  sql,
  type SQL,
} from "drizzle-orm";
import type {
  ConversationsQuery,
  ConversationSummary,
  Page,
} from "#shared/agent-read";
import { agent, conversation, principal, toolCall, turn } from "../db/schema";
import type { LedgerContext } from "../ledger";
import { decodeCursor, encodeCursor } from "../utils/page";
import type { TenantTx } from "../utils/tenant";
import { presentSignals } from "./metrics";
import { conversationOmissionCounts } from "./omissions";
import { findPrincipal, logicalCallKey } from "./slice";

/** Tool calls of a conversation: calls of kind `tool` (as Actions counts them) and those that failed. */
interface ToolCounts {
  calls: number;
  failed: number;
}

/**
 * Tool calls per conversation among `conversationIds`. The unit is the logical call of kind `tool`
 * (a client + server pair counts once, retrieval and rerank are not tool calls), the same as the
 * actions view; `failed` are those with status error on either side.
 */
async function toolCallCounts(
  tx: TenantTx,
  chain: LedgerContext,
  conversationIds: number[],
): Promise<Map<number, ToolCounts>> {
  if (conversationIds.length === 0) return new Map();
  const logical = tx
    .select({
      conversationId: turn.conversationId,
      failed: sql<boolean>`bool_or(${toolCall.status} = 'error')`.as("failed"),
    })
    .from(turn)
    .innerJoin(toolCall, eq(toolCall.turnId, turn.id))
    .where(
      and(
        eq(turn.tenantId, chain.tenantId),
        eq(turn.projectId, chain.projectId),
        eq(turn.environmentId, chain.environmentId),
        inArray(turn.conversationId, conversationIds),
        sql`coalesce(${toolCall.kind}, 'tool') = 'tool'`,
      ),
    )
    .groupBy(turn.conversationId, turn.id, logicalCallKey)
    .as("logical");
  const rows = await tx
    .select({
      conversationId: logical.conversationId,
      calls: sql<number>`count(*)::int`,
      failed: sql<number>`(count(*) filter (where ${logical.failed}))::int`,
    })
    .from(logical)
    .groupBy(logical.conversationId);
  return new Map(
    rows.flatMap((r) =>
      r.conversationId === null
        ? []
        : [[r.conversationId, { calls: r.calls, failed: r.failed }]],
    ),
  );
}

/** Conversations of the environment `chain` that match `query`. An unknown user gives an empty page. */
export async function listConversations(
  tx: TenantTx,
  chain: LedgerContext,
  query: ConversationsQuery,
): Promise<Page<ConversationSummary>> {
  const filters: SQL[] = [
    eq(conversation.tenantId, chain.tenantId),
    eq(conversation.projectId, chain.projectId),
    eq(conversation.environmentId, chain.environmentId),
  ];
  if (query.from !== undefined) {
    const from = new Date(query.from);
    filters.push(
      gte(
        query.dateMode === "active"
          ? conversation.lastSeen
          : conversation.firstSeen,
        from,
      ),
    );
  }
  if (query.to !== undefined)
    filters.push(lt(conversation.firstSeen, new Date(query.to)));
  if (query.agent !== undefined)
    filters.push(eq(conversation.agentId, query.agent));
  if (query.user !== undefined) {
    const principalId = await findPrincipal(tx, chain, query.user);
    if (principalId === null) return { items: [], nextCursor: null };
    filters.push(eq(conversation.principalId, principalId));
  }
  const after =
    query.cursor === undefined ? null : decodeCursor(query.cursor, true);
  if (after?.time) {
    filters.push(
      or(
        lt(conversation.firstSeen, after.time),
        and(
          eq(conversation.firstSeen, after.time),
          lt(conversation.id, after.id),
        ),
      ) ?? sql`true`,
    );
  }
  const rows = await tx
    .select({
      id: conversation.id,
      key: conversation.conversationKey,
      firstSeen: conversation.firstSeen,
      lastSeen: conversation.lastSeen,
      agentId: agent.id,
      serviceName: agent.serviceName,
      agentName: agent.name,
      principalRef: principal.userRef,
      turnCount: sql<number>`(select count(*) from ${turn} where ${turn.conversationId} = ${conversation.id})::int`,
    })
    .from(conversation)
    .leftJoin(agent, eq(agent.id, conversation.agentId))
    .leftJoin(principal, eq(principal.id, conversation.principalId))
    .where(and(...filters))
    .orderBy(desc(conversation.firstSeen), desc(conversation.id))
    .limit(query.limit + 1);
  const page = rows.slice(0, query.limit);
  const last = page.at(-1);
  // Facts of the page only: bounded by `limit` conversations, by turn and tool call indexes.
  const ids = page.map((r) => r.id);
  const present = await presentSignals(tx, chain);
  const tools = present.has("S3") ? await toolCallCounts(tx, chain, ids) : null;
  const omissions = await conversationOmissionCounts(tx, chain, ids, present);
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
      toolCalls: tools === null ? null : (tools.get(r.id)?.calls ?? 0),
      failedToolCalls: tools === null ? null : (tools.get(r.id)?.failed ?? 0),
      omissions:
        omissions.total === null ? null : (omissions.total.get(r.id) ?? 0),
      omissionKindsUnavailable: omissions.unavailable,
    })),
    nextCursor:
      rows.length > query.limit && last
        ? encodeCursor(last.firstSeen, last.id)
        : null,
  };
}
