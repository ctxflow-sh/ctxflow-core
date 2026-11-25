/**
 * Conversation list (M08 T3): newest first by (first_seen, id), filtered by agent, user and the
 * first time the conversation was seen. The keyset is the order, so a cursor stays valid with the
 * same filters. A pure function of the database: the caller opens the tenant transaction.
 */
import { and, desc, eq, exists, gte, lt, or, sql, type SQL } from "drizzle-orm";
import { z } from "zod";
import type {
  ConversationListFilters,
  ConversationsQuery,
  ConversationPage,
  IssueCounts,
  OmissionCounts,
} from "#shared/agent-read";
import { OMISSION_KINDS, type OmissionKind } from "#shared/omissions";
import {
  agent,
  contextItem,
  conversation,
  principal,
  toolCall,
  turn,
} from "../db/schema";
import type { LedgerContext } from "../ledger";
import { decodeCursor, encodeCursor } from "../utils/page";
import type { TenantTx } from "../utils/tenant";
import { presentSignals } from "./metrics";
import {
  conversationHasOmission,
  conversationOmissionCounts,
  conversationOmissionKinds,
  withOmissionConversations,
} from "./omissions";
import { findPrincipal } from "./slice";

/**
 * WHERE conditions of the conversations that match the list filters; null when none can match (an
 * unknown user). `document` keeps the conversations with a retrieved item whose C1 `source_id` is
 * that document: the hash column of the item answers the index, the exact comparison rules out
 * collisions.
 */
async function conversationFilters(
  tx: TenantTx,
  chain: LedgerContext,
  query: ConversationListFilters,
): Promise<SQL[] | null> {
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
    if (principalId === null) return null;
    filters.push(eq(conversation.principalId, principalId));
  }
  if (query.document !== undefined) {
    filters.push(
      exists(
        tx
          .select({ one: sql`1` })
          .from(contextItem)
          .innerJoin(toolCall, eq(toolCall.id, contextItem.toolCallId))
          .innerJoin(turn, eq(turn.id, toolCall.turnId))
          .where(
            and(
              eq(contextItem.tenantId, chain.tenantId),
              eq(contextItem.projectId, chain.projectId),
              eq(contextItem.environmentId, chain.environmentId),
              sql`${contextItem.sourceMd5} = md5(${query.document})`,
              sql`${contextItem.declaredC1} ->> 'ctxflow.source_id' = ${query.document}`,
              eq(turn.conversationId, conversation.id),
            ),
          ),
      ),
    );
  }
  return filters;
}

/** `kind` of each omission of a conversation as counts: null for a kind that is not available. */
function omissionCountsOf(
  available: ReadonlySet<OmissionKind>,
  counts: ReadonlyMap<OmissionKind, number> | undefined,
): OmissionCounts {
  const of = (kind: OmissionKind): number | null =>
    available.has(kind) ? (counts?.get(kind) ?? 0) : null;
  return {
    context_ignored: of("context_ignored"),
    no_retrieval: of("no_retrieval"),
    tool_failed: of("tool_failed"),
    stale_context: of("stale_context"),
  };
}

/** Conversations of the environment `chain` that match `query`. An unknown user gives an empty page. */
export async function listConversations(
  tx: TenantTx,
  chain: LedgerContext,
  query: ConversationsQuery,
): Promise<ConversationPage> {
  const present = await presentSignals(tx, chain);
  const { available: kinds, unavailable } = await conversationOmissionKinds(
    tx,
    chain,
    present,
  );
  const filters = await conversationFilters(tx, chain, query);
  const empty: ConversationPage = {
    items: [],
    nextCursor: null,
    omissionKindsUnavailable: unavailable,
  };
  if (filters === null) return empty;
  if (query.kind !== undefined) {
    // A kind the environment cannot compute lists nothing: its rows would be false.
    if (!kinds.includes(query.kind)) return empty;
    filters.push(
      conversationHasOmission(tx, chain, [query.kind], conversation.id),
    );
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
  // Facts of the page only: bounded by `limit` conversations, by the turn index.
  const ids = page.map((r) => r.id);
  const omissions = await conversationOmissionCounts(tx, chain, ids, kinds);
  const available = new Set(kinds);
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
      omissionsByKind: omissionCountsOf(available, omissions.get(r.id)),
      omissionKindsUnavailable: unavailable,
    })),
    nextCursor:
      rows.length > query.limit && last
        ? encodeCursor(last.firstSeen, last.id)
        : null,
    omissionKindsUnavailable: unavailable,
  };
}

/** Row of the issue counts query. */
const issueCountRow = z.object({ kind: z.string(), n: z.number().int() });

/**
 * Of the conversations that match `query` (the list filters, no page, no kind), how many have at
 * least one omission of each kind. A kind the environment cannot compute is null, never 0.
 */
export async function conversationIssueCounts(
  tx: TenantTx,
  chain: LedgerContext,
  query: ConversationListFilters,
): Promise<IssueCounts> {
  const filters = await conversationFilters(tx, chain, query);
  const present = await presentSignals(tx, chain);
  const { available: kinds, unavailable } = await conversationOmissionKinds(
    tx,
    chain,
    present,
  );
  const empty: IssueCounts = {
    conversations: 0,
    byKind: omissionCountsOf(new Set(kinds), undefined),
    unavailable,
  };
  if (filters === null) return empty;
  const [totalRow] = await tx
    .select({ total: sql<number>`count(*)::int` })
    .from(conversation)
    .where(and(...filters));
  const counts = new Map<OmissionKind, number>();
  if (kinds.length > 0) {
    const rows = await tx.execute(sql`
      ${withOmissionConversations(tx, chain, kinds)}
      select m.kind as kind, count(distinct m.conversation_id)::int as n
      from m join ${conversation} on ${conversation.id} = m.conversation_id
      where ${sql.join(filters, sql` and `)}
      group by m.kind`);
    for (const r of rows.map((row) => issueCountRow.parse(row))) {
      const kind = OMISSION_KINDS.find((k) => k === r.kind);
      if (kind !== undefined) counts.set(kind, r.n);
    }
  }
  return {
    conversations: totalRow?.total ?? 0,
    byKind: omissionCountsOf(new Set(kinds), counts),
    unavailable,
  };
}
