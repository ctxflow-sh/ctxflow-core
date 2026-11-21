/**
 * Idempotent writes of the canonical entities (M06 T2). Every upsert has a natural unique key
 * and rewrites a row only when a value would change (`IS DISTINCT FROM`), so normalizing the
 * same chain twice touches no row. Aggregate rows (agent, principal, conversation, signal) keep
 * the evidence of their first sighting; per-trace rows (turn, tool call, context item) are
 * rebuilt from all the spans of the trace, so their evidence is replaced.
 */
import { and, eq, inArray, sql, type SQL } from "drizzle-orm";
import type { PgColumn } from "drizzle-orm/pg-core";
import {
  agent,
  contextItem,
  conversation,
  environmentSignal,
  principal,
  toolCall,
  turn,
} from "../db/schema";
import type { LedgerContext } from "../ledger";
import type { TenantTx } from "../utils/tenant";
import type {
  AgentDraft,
  ContextItemDraft,
  ConversationDraft,
  Entities,
  PrincipalDraft,
  Provenance,
  SignalDraft,
  ToolCallDraft,
  TurnDraft,
} from "./types";

/** Rows per INSERT statement. */
const CHUNK = 500;

function chunks<T>(items: readonly T[]): T[][] {
  const out: T[][] = [];
  for (let i = 0; i < items.length; i += CHUNK)
    out.push(items.slice(i, i + CHUNK));
  return out;
}

function provColumns(p: Provenance) {
  return {
    confidence: p.confidence,
    method: p.method,
    adapter: p.adapter,
    adapterVersion: p.adapterVersion,
    evidenceIds: [...p.evidenceSeqs],
  };
}

/** `excluded.<column>`: the value proposed by the INSERT of an upsert. */
function excluded(column: PgColumn): SQL {
  return sql.raw(`excluded."${column.name}"`);
}

/** True when any of the columns would change; the guard of every `DO UPDATE`. */
function anyChange(...columns: PgColumn[]): SQL {
  const parts = columns.map((c) => sql`${c} is distinct from ${excluded(c)}`);
  return sql.join(parts, sql` or `);
}

/** Provenance columns that a per-trace row replaces on every rebuild. */
function replaceProv(t: {
  confidence: PgColumn;
  method: PgColumn;
  adapter: PgColumn;
  adapterVersion: PgColumn;
  evidenceIds: PgColumn;
}) {
  return {
    set: {
      confidence: excluded(t.confidence),
      method: excluded(t.method),
      adapter: excluded(t.adapter),
      adapterVersion: excluded(t.adapterVersion),
      evidenceIds: excluded(t.evidenceIds),
    },
    columns: [
      t.confidence,
      t.method,
      t.adapter,
      t.adapterVersion,
      t.evidenceIds,
    ],
  };
}

type Key = Pick<LedgerContext, "tenantId" | "projectId" | "environmentId">;
const keyOf = (chain: LedgerContext): Key => ({
  tenantId: chain.tenantId,
  projectId: chain.projectId,
  environmentId: chain.environmentId,
});

/** Aggregates drafts of one key: first provenance wins, time range is the union. */
export function aggregateConversations(
  drafts: readonly ConversationDraft[],
): ConversationDraft[] {
  const byKey = new Map<string, ConversationDraft>();
  for (const d of drafts) {
    const kept = byKey.get(d.conversationKey);
    byKey.set(
      d.conversationKey,
      kept === undefined
        ? d
        : {
            ...kept,
            serviceName: kept.serviceName ?? d.serviceName,
            userRef: kept.userRef ?? d.userRef,
            firstSeen:
              d.firstSeen < kept.firstSeen ? d.firstSeen : kept.firstSeen,
            lastSeen: d.lastSeen > kept.lastSeen ? d.lastSeen : kept.lastSeen,
          },
    );
  }
  return [...byKey.values()];
}

export function aggregateSignals(drafts: readonly SignalDraft[]): {
  draft: SignalDraft;
  firstSeen: Date;
  lastSeen: Date;
}[] {
  const bySignal = new Map<
    string,
    { draft: SignalDraft; firstSeen: Date; lastSeen: Date }
  >();
  for (const d of drafts) {
    const kept = bySignal.get(d.signal);
    bySignal.set(
      d.signal,
      kept === undefined
        ? { draft: d, firstSeen: d.seenAt, lastSeen: d.seenAt }
        : {
            draft: {
              ...kept.draft,
              coverage: d.coverage ?? kept.draft.coverage,
            },
            firstSeen: d.seenAt < kept.firstSeen ? d.seenAt : kept.firstSeen,
            lastSeen: d.seenAt > kept.lastSeen ? d.seenAt : kept.lastSeen,
          },
    );
  }
  return [...bySignal.values()];
}

async function upsertAgents(
  tx: TenantTx,
  chain: LedgerContext,
  drafts: readonly AgentDraft[],
): Promise<void> {
  for (const part of chunks(drafts)) {
    await tx
      .insert(agent)
      .values(
        part.map((d) => ({
          ...keyOf(chain),
          serviceName: d.serviceName,
          name: d.name,
          runtime: d.runtime,
          ...provColumns(d.prov),
        })),
      )
      .onConflictDoNothing();
  }
}

async function upsertPrincipals(
  tx: TenantTx,
  chain: LedgerContext,
  drafts: readonly PrincipalDraft[],
): Promise<void> {
  for (const part of chunks(drafts)) {
    await tx
      .insert(principal)
      .values(
        part.map((d) => ({
          ...keyOf(chain),
          userRef: d.userRef,
          kind: d.kind ?? "human",
          ...provColumns(d.prov),
        })),
      )
      .onConflictDoNothing();
  }
}

async function agentIds(
  tx: TenantTx,
  chain: LedgerContext,
  names: readonly string[],
): Promise<Map<string, number>> {
  if (names.length === 0) return new Map();
  const rows = await tx
    .select({ id: agent.id, name: agent.serviceName })
    .from(agent)
    .where(
      and(
        eq(agent.environmentId, chain.environmentId),
        inArray(agent.serviceName, [...names]),
      ),
    );
  return new Map(rows.map((r) => [r.name, r.id]));
}

async function principalIds(
  tx: TenantTx,
  chain: LedgerContext,
  refs: readonly string[],
): Promise<Map<string, number>> {
  if (refs.length === 0) return new Map();
  const rows = await tx
    .select({ id: principal.id, ref: principal.userRef })
    .from(principal)
    .where(
      and(
        eq(principal.environmentId, chain.environmentId),
        inArray(principal.userRef, [...refs]),
      ),
    );
  return new Map(rows.map((r) => [r.ref, r.id]));
}

async function upsertConversations(
  tx: TenantTx,
  chain: LedgerContext,
  drafts: readonly ConversationDraft[],
  agents: Map<string, number>,
  principals: Map<string, number>,
): Promise<Map<string, number>> {
  for (const part of chunks(drafts)) {
    await tx
      .insert(conversation)
      .values(
        part.map((d) => ({
          ...keyOf(chain),
          conversationKey: d.conversationKey,
          agentId:
            d.serviceName === undefined
              ? null
              : (agents.get(d.serviceName) ?? null),
          principalId:
            d.userRef === undefined
              ? null
              : (principals.get(d.userRef) ?? null),
          firstSeen: d.firstSeen,
          lastSeen: d.lastSeen,
          ...provColumns(d.prov),
        })),
      )
      .onConflictDoUpdate({
        target: [
          conversation.tenantId,
          conversation.projectId,
          conversation.environmentId,
          conversation.conversationKey,
        ],
        set: {
          agentId: sql`coalesce(${conversation.agentId}, ${excluded(conversation.agentId)})`,
          principalId: sql`coalesce(${conversation.principalId}, ${excluded(conversation.principalId)})`,
          firstSeen: sql`least(${conversation.firstSeen}, ${excluded(conversation.firstSeen)})`,
          lastSeen: sql`greatest(${conversation.lastSeen}, ${excluded(conversation.lastSeen)})`,
        },
        setWhere: sql`${conversation.firstSeen} > ${excluded(conversation.firstSeen)}
          or ${conversation.lastSeen} < ${excluded(conversation.lastSeen)}
          or (${conversation.agentId} is null and ${excluded(conversation.agentId)} is not null)
          or (${conversation.principalId} is null and ${excluded(conversation.principalId)} is not null)`,
      });
  }
  if (drafts.length === 0) return new Map();
  const rows = await tx
    .select({ id: conversation.id, key: conversation.conversationKey })
    .from(conversation)
    .where(
      and(
        eq(conversation.environmentId, chain.environmentId),
        inArray(
          conversation.conversationKey,
          drafts.map((d) => d.conversationKey),
        ),
      ),
    );
  return new Map(rows.map((r) => [r.key, r.id]));
}

async function upsertTurns(
  tx: TenantTx,
  chain: LedgerContext,
  drafts: readonly TurnDraft[],
  conversations: Map<string, number>,
  agents: Map<string, number>,
): Promise<void> {
  const prov = replaceProv(turn);
  for (const part of chunks(drafts)) {
    await tx
      .insert(turn)
      .values(
        part.map((d) => ({
          ...keyOf(chain),
          traceId: d.traceId,
          rootSpanId: d.rootSpanId,
          conversationId:
            d.conversationKey === undefined
              ? null
              : (conversations.get(d.conversationKey) ?? null),
          agentId:
            d.serviceName === undefined
              ? null
              : (agents.get(d.serviceName) ?? null),
          startedAt: d.startedAt ?? null,
          endedAt: d.endedAt ?? null,
          tokensIn: d.tokensIn ?? null,
          tokensOut: d.tokensOut ?? null,
          status: d.status ?? null,
          ...provColumns(d.prov),
        })),
      )
      .onConflictDoUpdate({
        target: [
          turn.tenantId,
          turn.projectId,
          turn.environmentId,
          turn.traceId,
          turn.rootSpanId,
        ],
        set: {
          conversationId: excluded(turn.conversationId),
          agentId: excluded(turn.agentId),
          startedAt: excluded(turn.startedAt),
          endedAt: excluded(turn.endedAt),
          tokensIn: excluded(turn.tokensIn),
          tokensOut: excluded(turn.tokensOut),
          status: excluded(turn.status),
          ...prov.set,
        },
        setWhere: anyChange(
          turn.conversationId,
          turn.agentId,
          turn.startedAt,
          turn.endedAt,
          turn.tokensIn,
          turn.tokensOut,
          turn.status,
          ...prov.columns,
        ),
      });
  }
}

/** Ids of the turns of these traces, by trace id (one turn per trace after `dedup`). */
async function turnIdsByTrace(
  tx: TenantTx,
  chain: LedgerContext,
  traceIds: readonly string[],
): Promise<Map<string, number>> {
  if (traceIds.length === 0) return new Map();
  const rows = await tx
    .select({ id: turn.id, trace: turn.traceId, root: turn.rootSpanId })
    .from(turn)
    .where(
      and(
        eq(turn.environmentId, chain.environmentId),
        inArray(turn.traceId, [...traceIds]),
      ),
    );
  return new Map(rows.map((r) => [`${r.trace}/${r.root}`, r.id]));
}

async function upsertToolCalls(
  tx: TenantTx,
  chain: LedgerContext,
  drafts: readonly ToolCallDraft[],
  turnByTrace: Map<string, number>,
): Promise<void> {
  const prov = replaceProv(toolCall);
  const rows = drafts.flatMap((d) => {
    const turnId = turnByTrace.get(d.traceId);
    return turnId === undefined ? [] : [{ d, turnId }];
  });
  for (const part of chunks(rows)) {
    await tx
      .insert(toolCall)
      .values(
        part.map(({ d, turnId }) => ({
          ...keyOf(chain),
          turnId,
          spanRef: d.spanRef,
          toolName: d.toolName,
          side: d.side,
          status: d.status ?? null,
          pairId: d.pairId ?? null,
          ...provColumns(d.prov),
        })),
      )
      .onConflictDoUpdate({
        target: [toolCall.turnId, toolCall.spanRef],
        set: {
          toolName: excluded(toolCall.toolName),
          side: excluded(toolCall.side),
          status: excluded(toolCall.status),
          pairId: excluded(toolCall.pairId),
          ...prov.set,
        },
        setWhere: anyChange(
          toolCall.toolName,
          toolCall.side,
          toolCall.status,
          toolCall.pairId,
          ...prov.columns,
        ),
      });
  }
}

async function upsertContextItems(
  tx: TenantTx,
  chain: LedgerContext,
  drafts: readonly ContextItemDraft[],
  turnByTrace: Map<string, number>,
  toolIds: Map<string, number>,
): Promise<void> {
  const prov = replaceProv(contextItem);
  const rows = drafts.flatMap((d) => {
    const turnId = turnByTrace.get(d.traceId);
    const toolCallId =
      turnId === undefined
        ? undefined
        : toolIds.get(`${turnId}/${d.toolSpanRef}`);
    return toolCallId === undefined ? [] : [{ d, toolCallId }];
  });
  for (const part of chunks(rows)) {
    await tx
      .insert(contextItem)
      .values(
        part.map(({ d, toolCallId }) => ({
          ...keyOf(chain),
          toolCallId,
          rank: d.rank,
          kind: d.kind,
          itemRef: d.itemRef,
          score: d.score ?? null,
          declaredC1: d.declaredC1 ?? null,
          contentHash: d.contentHash ?? null,
          ...provColumns(d.prov),
        })),
      )
      .onConflictDoUpdate({
        target: [contextItem.toolCallId, contextItem.rank],
        set: {
          kind: excluded(contextItem.kind),
          itemRef: excluded(contextItem.itemRef),
          score: excluded(contextItem.score),
          declaredC1: excluded(contextItem.declaredC1),
          contentHash: excluded(contextItem.contentHash),
          ...prov.set,
        },
        setWhere: anyChange(
          contextItem.kind,
          contextItem.itemRef,
          contextItem.score,
          contextItem.declaredC1,
          contextItem.contentHash,
          ...prov.columns,
        ),
      });
  }
}

async function upsertSignals(
  tx: TenantTx,
  chain: LedgerContext,
  drafts: readonly SignalDraft[],
): Promise<void> {
  const rows = aggregateSignals(drafts);
  for (const part of chunks(rows)) {
    await tx
      .insert(environmentSignal)
      .values(
        part.map(({ draft, firstSeen, lastSeen }) => ({
          ...keyOf(chain),
          signal: draft.signal,
          firstSeen,
          lastSeen,
          coverage: draft.coverage ?? null,
          ...provColumns(draft.prov),
        })),
      )
      .onConflictDoUpdate({
        target: [
          environmentSignal.tenantId,
          environmentSignal.projectId,
          environmentSignal.environmentId,
          environmentSignal.signal,
        ],
        set: {
          firstSeen: sql`least(${environmentSignal.firstSeen}, ${excluded(environmentSignal.firstSeen)})`,
          lastSeen: sql`greatest(${environmentSignal.lastSeen}, ${excluded(environmentSignal.lastSeen)})`,
          coverage: sql`coalesce(${excluded(environmentSignal.coverage)}, ${environmentSignal.coverage})`,
        },
        setWhere: sql`${environmentSignal.firstSeen} > ${excluded(environmentSignal.firstSeen)}
          or ${environmentSignal.lastSeen} < ${excluded(environmentSignal.lastSeen)}
          or ${environmentSignal.coverage} is distinct from coalesce(${excluded(environmentSignal.coverage)}, ${environmentSignal.coverage})`,
      });
  }
}

/** Numbers the turns of the conversations by start time. Rewrites only the rows that move. */
async function renumberTurns(
  tx: TenantTx,
  conversationIds: readonly number[],
): Promise<void> {
  if (conversationIds.length === 0) return;
  const ids = sql.join(
    conversationIds.map((i) => sql`${i}`),
    sql`, `,
  );
  await tx.execute(sql`
    update turn t set seq = r.n
    from (
      select id, (row_number() over (
        partition by conversation_id
        order by started_at nulls last, trace_id, root_span_id))::int as n
      from turn where conversation_id in (${ids})
    ) r
    where t.id = r.id and t.seq is distinct from r.n`);
}

/** Removes the turns, tool calls and items of these traces that the rebuild no longer yields. */
async function deleteStale(
  tx: TenantTx,
  chain: LedgerContext,
  traceIds: readonly string[],
  keep: { turns: number[]; toolCalls: number[]; items: number[] },
): Promise<void> {
  if (traceIds.length === 0) return;
  const inTraces = and(
    eq(turn.environmentId, chain.environmentId),
    inArray(turn.traceId, [...traceIds]),
  );
  const turnRows = await tx.select({ id: turn.id }).from(turn).where(inTraces);
  const turnIds = turnRows.map((r) => r.id);
  if (turnIds.length === 0) return;
  const staleItems = await tx
    .select({ id: contextItem.id })
    .from(contextItem)
    .innerJoin(toolCall, eq(contextItem.toolCallId, toolCall.id))
    .where(inArray(toolCall.turnId, turnIds));
  const dropItems = staleItems
    .map((r) => r.id)
    .filter((id) => !keep.items.includes(id));
  if (dropItems.length > 0) {
    await tx.delete(contextItem).where(inArray(contextItem.id, dropItems));
  }
  const tools = await tx
    .select({ id: toolCall.id })
    .from(toolCall)
    .where(inArray(toolCall.turnId, turnIds));
  const dropTools = tools
    .map((r) => r.id)
    .filter((id) => !keep.toolCalls.includes(id));
  if (dropTools.length > 0) {
    await tx.delete(toolCall).where(inArray(toolCall.id, dropTools));
  }
  const dropTurns = turnIds.filter((id) => !keep.turns.includes(id));
  if (dropTurns.length > 0) {
    await tx.delete(turn).where(inArray(turn.id, dropTurns));
  }
}

/**
 * Writes the merged entities of the traces rebuilt in a batch. `traceIds` are all the traces
 * that were rebuilt, also those that now yield nothing (their stale rows are removed).
 */
export async function writeEntities(
  tx: TenantTx,
  chain: LedgerContext,
  traceIds: readonly string[],
  merged: Entities,
): Promise<void> {
  await upsertAgents(tx, chain, merged.agents);
  await upsertPrincipals(tx, chain, merged.principals);
  const conversations = aggregateConversations(merged.conversations);
  const agentNames = [
    ...new Set(
      [
        ...conversations.map((c) => c.serviceName),
        ...merged.turns.map((t) => t.serviceName),
      ].filter((n): n is string => n !== undefined),
    ),
  ];
  const userRefs = [
    ...new Set(
      conversations
        .map((c) => c.userRef)
        .filter((r): r is string => r !== undefined),
    ),
  ];
  const agents = await agentIds(tx, chain, agentNames);
  const principals = await principalIds(tx, chain, userRefs);
  const conversationIds = await upsertConversations(
    tx,
    chain,
    conversations,
    agents,
    principals,
  );
  await upsertTurns(tx, chain, merged.turns, conversationIds, agents);
  const turnIds = await turnIdsByTrace(tx, chain, traceIds);
  const turnByTrace = new Map<string, number>();
  for (const t of merged.turns) {
    const id = turnIds.get(`${t.traceId}/${t.rootSpanId}`);
    if (id !== undefined) turnByTrace.set(t.traceId, id);
  }
  await upsertToolCalls(tx, chain, merged.toolCalls, turnByTrace);
  const turnIdList = [...turnByTrace.values()];
  const toolRows =
    turnIdList.length === 0
      ? []
      : await tx
          .select({
            id: toolCall.id,
            turnId: toolCall.turnId,
            ref: toolCall.spanRef,
          })
          .from(toolCall)
          .where(inArray(toolCall.turnId, turnIdList));
  const toolIds = new Map(toolRows.map((r) => [`${r.turnId}/${r.ref}`, r.id]));
  await upsertContextItems(
    tx,
    chain,
    merged.contextItems,
    turnByTrace,
    toolIds,
  );
  const keptTools = merged.toolCalls.flatMap((d) => {
    const turnId = turnByTrace.get(d.traceId);
    const id =
      turnId === undefined ? undefined : toolIds.get(`${turnId}/${d.spanRef}`);
    return id === undefined ? [] : [id];
  });
  const itemRows =
    keptTools.length === 0
      ? []
      : await tx
          .select({
            id: contextItem.id,
            toolCallId: contextItem.toolCallId,
            rank: contextItem.rank,
          })
          .from(contextItem)
          .where(inArray(contextItem.toolCallId, keptTools));
  const wantedItems = new Set(
    merged.contextItems.flatMap((d) => {
      const turnId = turnByTrace.get(d.traceId);
      const tool =
        turnId === undefined
          ? undefined
          : toolIds.get(`${turnId}/${d.toolSpanRef}`);
      return tool === undefined ? [] : [`${tool}/${d.rank}`];
    }),
  );
  await deleteStale(tx, chain, traceIds, {
    turns: turnIdList,
    toolCalls: keptTools,
    items: itemRows
      .filter((r) => wantedItems.has(`${r.toolCallId}/${r.rank}`))
      .map((r) => r.id),
  });
  await renumberTurns(tx, [...new Set(conversationIds.values())]);
  await upsertSignals(tx, chain, merged.signals);
}
