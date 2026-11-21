/**
 * Idempotent writes of the canonical entities (M06 T2). Every upsert has a natural unique key
 * and rewrites a row only when a value would change (`IS DISTINCT FROM`), so normalizing the
 * same chain twice touches no row. Per-trace rows (turn, tool call, context item) are rebuilt
 * from all the spans of the trace, so their evidence is replaced and stale rows are deleted.
 * Aggregate rows (agent, principal, conversation, signal) are built from the new spans only and
 * merged into the stored row in SQL (see `aggregate.ts`): evidence is the sorted union, times are
 * min/max, attributes take the latest non-null value. Every query also filters by tenant and
 * project (defence in depth on top of RLS).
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
import {
  aggregateAgents,
  aggregateConversations,
  aggregatePrincipals,
  aggregateSignals,
} from "./aggregate";
import { unionSeqs, type TraceEntities } from "./dedup";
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

/** Drafts of the aggregate entities, from the new spans of a batch, in `seq` order. */
export type AggregateEntities = Pick<
  Entities,
  "agents" | "principals" | "conversations" | "signals"
>;

/** Rows per INSERT statement. */
const CHUNK = 500;
/** Values per `IN` list: far below the 65534 parameters of one statement. */
const IN_CHUNK = 5000;

function chunks<T>(items: readonly T[], size = CHUNK): T[][] {
  const out: T[][] = [];
  for (let i = 0; i < items.length; i += size)
    out.push(items.slice(i, i + size));
  return out;
}

/** Runs `fn` over slices of `ids`: an unbounded `IN` list breaks a long trace. */
async function inSlices(
  ids: readonly number[],
  fn: (slice: number[]) => Promise<unknown>,
): Promise<void> {
  for (const slice of chunks(ids, IN_CHUNK)) await fn(slice);
}

function provColumns(p: Provenance) {
  return {
    confidence: p.confidence,
    method: p.method,
    adapter: p.adapter,
    adapterVersion: p.adapterVersion,
    evidenceIds: unionSeqs(p.evidenceSeqs, []),
  };
}

/** `excluded.<column>`: the value proposed by the INSERT of an upsert. */
function excluded(column: PgColumn): SQL {
  return sql.raw(`excluded."${column.name}"`);
}

/** Evidence of the stored row united with the proposed one, sorted, no repeats (P6). */
function unionEvidence(column: PgColumn): SQL {
  return sql`array(select distinct unnest(${column} || ${excluded(column)}) order by 1)`;
}

/** True when any of the columns would change; the guard of every `DO UPDATE`. */
function anyChange(...columns: PgColumn[]): SQL {
  const parts = columns.map((c) => sql`${c} is distinct from ${excluded(c)}`);
  return sql.join(parts, sql` or `);
}

/** Filter of one chain (tenant, project, environment) on a table with the chain key columns. */
function inChain(
  t: { tenantId: PgColumn; projectId: PgColumn; environmentId: PgColumn },
  chain: LedgerContext,
): SQL | undefined {
  return and(
    eq(t.tenantId, chain.tenantId),
    eq(t.projectId, chain.projectId),
    eq(t.environmentId, chain.environmentId),
  );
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
          name: d.name ?? null,
          runtime: d.runtime ?? null,
          ...provColumns(d.prov),
        })),
      )
      .onConflictDoUpdate({
        target: [
          agent.tenantId,
          agent.projectId,
          agent.environmentId,
          agent.serviceName,
        ],
        set: {
          name: sql`coalesce(${excluded(agent.name)}, ${agent.name})`,
          runtime: sql`coalesce(${excluded(agent.runtime)}, ${agent.runtime})`,
          evidenceIds: unionEvidence(agent.evidenceIds),
        },
        setWhere: sql`${agent.name} is distinct from coalesce(${excluded(agent.name)}, ${agent.name})
          or ${agent.runtime} is distinct from coalesce(${excluded(agent.runtime)}, ${agent.runtime})
          or ${agent.evidenceIds} is distinct from ${unionEvidence(agent.evidenceIds)}`,
      });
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
      .onConflictDoUpdate({
        target: [
          principal.tenantId,
          principal.projectId,
          principal.environmentId,
          principal.userRef,
        ],
        set: {
          kind: excluded(principal.kind),
          evidenceIds: unionEvidence(principal.evidenceIds),
        },
        setWhere: sql`${principal.kind} is distinct from ${excluded(principal.kind)}
          or ${principal.evidenceIds} is distinct from ${unionEvidence(principal.evidenceIds)}`,
      });
  }
}

async function agentIds(
  tx: TenantTx,
  chain: LedgerContext,
  names: readonly string[],
): Promise<Map<string, number>> {
  const out = new Map<string, number>();
  for (const part of chunks(names, IN_CHUNK)) {
    const rows = await tx
      .select({ id: agent.id, name: agent.serviceName })
      .from(agent)
      .where(and(inChain(agent, chain), inArray(agent.serviceName, part)));
    for (const r of rows) out.set(r.name, r.id);
  }
  return out;
}

async function principalIds(
  tx: TenantTx,
  chain: LedgerContext,
  refs: readonly string[],
): Promise<Map<string, number>> {
  const out = new Map<string, number>();
  for (const part of chunks(refs, IN_CHUNK)) {
    const rows = await tx
      .select({ id: principal.id, ref: principal.userRef })
      .from(principal)
      .where(and(inChain(principal, chain), inArray(principal.userRef, part)));
    for (const r of rows) out.set(r.ref, r.id);
  }
  return out;
}

async function upsertConversations(
  tx: TenantTx,
  chain: LedgerContext,
  drafts: readonly ConversationDraft[],
  agents: Map<string, number>,
  principals: Map<string, number>,
): Promise<void> {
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
          agentId: sql`coalesce(${excluded(conversation.agentId)}, ${conversation.agentId})`,
          principalId: sql`coalesce(${excluded(conversation.principalId)}, ${conversation.principalId})`,
          firstSeen: sql`least(${conversation.firstSeen}, ${excluded(conversation.firstSeen)})`,
          lastSeen: sql`greatest(${conversation.lastSeen}, ${excluded(conversation.lastSeen)})`,
          evidenceIds: unionEvidence(conversation.evidenceIds),
        },
        setWhere: sql`${conversation.firstSeen} > ${excluded(conversation.firstSeen)}
          or ${conversation.lastSeen} < ${excluded(conversation.lastSeen)}
          or ${conversation.agentId} is distinct from coalesce(${excluded(conversation.agentId)}, ${conversation.agentId})
          or ${conversation.principalId} is distinct from coalesce(${excluded(conversation.principalId)}, ${conversation.principalId})
          or ${conversation.evidenceIds} is distinct from ${unionEvidence(conversation.evidenceIds)}`,
      });
  }
}

async function conversationIds(
  tx: TenantTx,
  chain: LedgerContext,
  keys: readonly string[],
): Promise<Map<string, number>> {
  const out = new Map<string, number>();
  for (const part of chunks(keys, IN_CHUNK)) {
    const rows = await tx
      .select({ id: conversation.id, key: conversation.conversationKey })
      .from(conversation)
      .where(
        and(
          inChain(conversation, chain),
          inArray(conversation.conversationKey, part),
        ),
      );
    for (const r of rows) out.set(r.key, r.id);
  }
  return out;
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
  toolIdOf: (d: ContextItemDraft) => number | undefined,
): Promise<void> {
  const prov = replaceProv(contextItem);
  const rows = drafts.flatMap((d) => {
    const toolCallId = toolIdOf(d);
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
          evidenceIds: unionEvidence(environmentSignal.evidenceIds),
        },
        setWhere: sql`${environmentSignal.firstSeen} > ${excluded(environmentSignal.firstSeen)}
          or ${environmentSignal.lastSeen} < ${excluded(environmentSignal.lastSeen)}
          or ${environmentSignal.coverage} is distinct from coalesce(${excluded(environmentSignal.coverage)}, ${environmentSignal.coverage})
          or ${environmentSignal.evidenceIds} is distinct from ${unionEvidence(environmentSignal.evidenceIds)}`,
      });
  }
}

/** Numbers the turns of the conversations by start time. Rewrites only the rows that move. */
async function renumberTurns(
  tx: TenantTx,
  chain: LedgerContext,
  conversationIdList: readonly number[],
): Promise<void> {
  for (const part of chunks(conversationIdList, IN_CHUNK)) {
    const ids = sql.join(
      part.map((i) => sql`${i}`),
      sql`, `,
    );
    await tx.execute(sql`
      update turn t set seq = r.n
      from (
        select id, (row_number() over (
          partition by conversation_id
          order by started_at nulls last, trace_id, root_span_id))::int as n
        from turn
        where tenant_id = ${chain.tenantId} and project_id = ${chain.projectId}
          and environment_id = ${chain.environmentId} and conversation_id in (${ids})
      ) r
      where t.id = r.id and t.tenant_id = ${chain.tenantId} and t.project_id = ${chain.projectId}
        and t.seq is distinct from r.n`);
  }
}

/**
 * Writes the entities of one batch. `traceIds` are all the traces rebuilt in it, also those that
 * now yield nothing (their stale rows are removed); `trace` is their merged output and `aggregate`
 * the drafts of the new spans only.
 */
export async function writeEntities(
  tx: TenantTx,
  chain: LedgerContext,
  traceIds: readonly string[],
  trace: TraceEntities,
  aggregate: AggregateEntities,
): Promise<void> {
  const agents = aggregateAgents(aggregate.agents);
  const principals = aggregatePrincipals(aggregate.principals);
  const conversations = aggregateConversations(aggregate.conversations);

  // Conversations the touched turns belong to now; their numbering changes if the turn moves
  // or disappears, and one left without turns is removed.
  const priorTurns: { id: number; conversationId: number | null }[] = [];
  for (const part of chunks(traceIds, IN_CHUNK)) {
    priorTurns.push(
      ...(await tx
        .select({ id: turn.id, conversationId: turn.conversationId })
        .from(turn)
        .where(and(inChain(turn, chain), inArray(turn.traceId, part)))),
    );
  }
  const priorConversations = new Set(
    priorTurns.flatMap((t) =>
      t.conversationId === null ? [] : [t.conversationId],
    ),
  );

  await upsertAgents(tx, chain, agents);
  await upsertPrincipals(tx, chain, principals);
  const agentIdMap = await agentIds(tx, chain, [
    ...new Set(
      [
        ...conversations.map((c) => c.serviceName),
        ...trace.turns.map((t) => t.serviceName),
      ].filter((n): n is string => n !== undefined),
    ),
  ]);
  const principalIdMap = await principalIds(tx, chain, [
    ...new Set(
      conversations
        .map((c) => c.userRef)
        .filter((r): r is string => r !== undefined),
    ),
  ]);
  await upsertConversations(
    tx,
    chain,
    conversations,
    agentIdMap,
    principalIdMap,
  );
  const conversationIdMap = await conversationIds(tx, chain, [
    ...new Set([
      ...conversations.map((c) => c.conversationKey),
      ...trace.turns.flatMap((t) =>
        t.conversationKey === undefined ? [] : [t.conversationKey],
      ),
    ]),
  ]);
  await upsertTurns(tx, chain, trace.turns, conversationIdMap, agentIdMap);

  // Ids of the turns of these traces (one per trace after `dedup`).
  const turnRows: { id: number; trace: string; root: string }[] = [];
  for (const part of chunks(traceIds, IN_CHUNK)) {
    turnRows.push(
      ...(await tx
        .select({ id: turn.id, trace: turn.traceId, root: turn.rootSpanId })
        .from(turn)
        .where(and(inChain(turn, chain), inArray(turn.traceId, part)))),
    );
  }
  const turnIdByKey = new Map(
    turnRows.map((r) => [`${r.trace}/${r.root}`, r.id]),
  );
  const turnByTrace = new Map<string, number>();
  for (const t of trace.turns) {
    const id = turnIdByKey.get(`${t.traceId}/${t.rootSpanId}`);
    if (id !== undefined) turnByTrace.set(t.traceId, id);
  }
  const keptTurns = new Set(turnByTrace.values());
  const keptTurnList = [...keptTurns];

  await upsertToolCalls(tx, chain, trace.toolCalls, turnByTrace);
  const toolRows: { id: number; turnId: number; ref: string }[] = [];
  await inSlices(keptTurnList, async (slice) => {
    toolRows.push(
      ...(await tx
        .select({
          id: toolCall.id,
          turnId: toolCall.turnId,
          ref: toolCall.spanRef,
        })
        .from(toolCall)
        .where(and(inChain(toolCall, chain), inArray(toolCall.turnId, slice)))),
    );
  });
  const toolIdByKey = new Map(
    toolRows.map((r) => [`${r.turnId}/${r.ref}`, r.id]),
  );
  const toolIdOfTool = (d: { traceId: string; spanRef: string }) => {
    const turnId = turnByTrace.get(d.traceId);
    return turnId === undefined
      ? undefined
      : toolIdByKey.get(`${turnId}/${d.spanRef}`);
  };
  const toolIdOfItem = (d: ContextItemDraft) =>
    toolIdOfTool({ traceId: d.traceId, spanRef: d.toolSpanRef });
  await upsertContextItems(tx, chain, trace.contextItems, toolIdOfItem);

  // Stale rows: items and tool calls the rebuild no longer yields, then turns that are no
  // longer the turn of their trace (their tool calls and items go with them: ON DELETE CASCADE).
  const wantedTools = new Set(
    trace.toolCalls.flatMap((d) => {
      const id = toolIdOfTool(d);
      return id === undefined ? [] : [id];
    }),
  );
  const wantedItems = new Set(
    trace.contextItems.flatMap((d) => {
      const tool = toolIdOfItem(d);
      return tool === undefined ? [] : [`${tool}/${d.rank}`];
    }),
  );
  const itemRows: { id: number; toolCallId: number; rank: number }[] = [];
  await inSlices(keptTurnList, async (slice) => {
    itemRows.push(
      ...(await tx
        .select({
          id: contextItem.id,
          toolCallId: contextItem.toolCallId,
          rank: contextItem.rank,
        })
        .from(contextItem)
        .innerJoin(
          toolCall,
          and(
            eq(contextItem.toolCallId, toolCall.id),
            eq(toolCall.tenantId, chain.tenantId),
            eq(toolCall.projectId, chain.projectId),
          ),
        )
        .where(
          and(inChain(contextItem, chain), inArray(toolCall.turnId, slice)),
        )),
    );
  });
  await inSlices(
    itemRows
      .filter((r) => !wantedItems.has(`${r.toolCallId}/${r.rank}`))
      .map((r) => r.id),
    (slice) =>
      tx
        .delete(contextItem)
        .where(
          and(inChain(contextItem, chain), inArray(contextItem.id, slice)),
        ),
  );
  await inSlices(
    toolRows.filter((r) => !wantedTools.has(r.id)).map((r) => r.id),
    (slice) =>
      tx
        .delete(toolCall)
        .where(and(inChain(toolCall, chain), inArray(toolCall.id, slice))),
  );
  await inSlices(
    turnRows.filter((r) => !keptTurns.has(r.id)).map((r) => r.id),
    (slice) =>
      tx.delete(turn).where(and(inChain(turn, chain), inArray(turn.id, slice))),
  );

  // Numbering of every conversation a touched turn was or is in; then drop the ones left empty.
  const affected = new Set(priorConversations);
  for (const t of trace.turns) {
    const id =
      t.conversationKey === undefined
        ? undefined
        : conversationIdMap.get(t.conversationKey);
    if (id !== undefined) affected.add(id);
  }
  await renumberTurns(tx, chain, [...affected]);
  await inSlices([...priorConversations], (slice) =>
    tx.delete(conversation).where(
      and(
        inChain(conversation, chain),
        inArray(conversation.id, slice),
        sql`not exists (select 1 from turn where turn.conversation_id = ${conversation.id}
          and turn.tenant_id = ${conversation.tenantId} and turn.project_id = ${conversation.projectId}
          and turn.environment_id = ${conversation.environmentId})`,
      ),
    ),
  );
  await upsertSignals(tx, chain, aggregate.signals);
}
