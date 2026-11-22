/**
 * Conversation list (M08 T3): newest first by (first_seen, id), filtered by agent, user and the
 * first time the conversation was seen. The keyset is the order, so a cursor stays valid with the
 * same filters. A pure function of the database: the caller opens the tenant transaction.
 */
import { and, desc, eq, gte, lt, or, sql, type SQL } from "drizzle-orm";
import type {
  ConversationsQuery,
  ConversationSummary,
  Page,
} from "#shared/agent-read";
import { agent, conversation, principal, turn } from "../db/schema";
import type { LedgerContext } from "../ledger";
import { decodeCursor, encodeCursor } from "../utils/page";
import type { TenantTx } from "../utils/tenant";
import { findPrincipal } from "./slice";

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
      rows.length > query.limit && last
        ? encodeCursor(last.firstSeen, last.id)
        : null,
  };
}
