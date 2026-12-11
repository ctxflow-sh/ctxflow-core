/**
 * Idempotent writes of the canonical entities (M06 T2). Every upsert has a natural unique key
 * and rewrites a row only when a value would change (`IS DISTINCT FROM`), so normalizing the
 * same chain twice touches no row. Per-trace rows (turn, tool call, context item) are rebuilt
 * from all the spans of the trace, so their evidence is replaced and stale rows are deleted.
 * Aggregate rows (agent, principal, conversation, signal) are built from the new spans only and
 * merged into the stored row in SQL (see `aggregate.ts`): evidence is summarized as first and last
 * `seq` plus a count of the new spans (the list goes to `evidence_link`, insert only), times are
 * min/max, attributes take the latest non-null value. The work of a batch is O(its new spans).
 * Every query also filters by tenant and project (defence in depth on top of RLS).
 */
import { and, eq, inArray, sql, type SQL } from "drizzle-orm";
import type { PgColumn, PgTable } from "drizzle-orm/pg-core";
import {
  agent,
  artifact,
  artifactEdge,
  artifactVersion,
  callOperation,
  contextItem,
  conversation,
  environmentSignal,
  evidenceLink,
  indexEvent,
  pipeline,
  principal,
  sourceEvent,
  step,
  toolCall,
  turn,
} from "../db/schema";
import type { LedgerContext } from "../ledger";
import { stableRef, turnRef } from "../utils/ref";
import type { TenantTx } from "../utils/tenant";
import {
  aggregateAgents,
  aggregateConversations,
  aggregatePrincipals,
  aggregateSignals,
  type SignalAggregate,
} from "./aggregate";
import type {
  ArtifactGraph,
  ArtifactRowDraft,
  EdgeDraft,
  PipelineRowDraft,
  VersionRef,
  VersionRowDraft,
} from "./artifacts";
import { unionSeqs } from "./evidence";
import { sourceKeyOf } from "../trace/keys";
import { clipUtf8 } from "../trace/values";
import { deriveSignals } from "./signals";
import type { TraceEntities } from "./dedup";
import {
  STUB_METHOD,
  type AgentDraft,
  type ContextItemDraft,
  type ConversationDraft,
  type Entities,
  type IndexEventDraft,
  type ObservedEventDraft,
  type PrincipalDraft,
  type Provenance,
  type RecordWriteLink,
  type ResolvedOperation,
  type SignalKind,
  type SourceEventDraft,
  type StepDraft,
  type ToolCallDraft,
  type TurnDraft,
} from "../trace/types";

/** Drafts of the aggregate entities, from the new spans of a batch, in `seq` order. */
export type AggregateEntities = Pick<
  Entities,
  | "agents"
  | "principals"
  | "conversations"
  | "signals"
  | "indexEvents"
  | "sourceEvents"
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

const provenanceColumns = (p: Provenance) => ({
  confidence: p.confidence,
  method: p.method,
  adapter: p.adapter,
  adapterVersion: p.adapterVersion,
});

/** Provenance and evidence list of a per-trace row. */
function provColumns(p: Provenance) {
  return {
    ...provenanceColumns(p),
    evidenceIds: unionSeqs(p.evidenceSeqs, []),
  };
}

/**
 * Provenance and evidence summary of an aggregate row from the draft of a batch. The draft's
 * seqs are the distinct new spans that mention the row, so the count never repeats a span.
 */
function aggColumns(p: Provenance) {
  const seqs = unionSeqs(p.evidenceSeqs, []);
  const first = seqs[0];
  const last = seqs.at(-1);
  if (first === undefined || last === undefined) {
    throw new Error("aggregate draft without evidence");
  }
  return {
    ...provenanceColumns(p),
    firstSeq: first,
    lastSeq: last,
    evidenceCount: seqs.length,
  };
}

/** `ON CONFLICT` merge of the evidence summary of an aggregate row (see `aggColumns`). */
function mergeSummary(t: {
  firstSeq: PgColumn;
  lastSeq: PgColumn;
  evidenceCount: PgColumn;
}) {
  return {
    firstSeq: sql`least(${t.firstSeq}, ${excluded(t.firstSeq)})`,
    lastSeq: sql`greatest(${t.lastSeq}, ${excluded(t.lastSeq)})`,
    evidenceCount: sql`${t.evidenceCount} + ${excluded(t.evidenceCount)}`,
  };
}

/**
 * `ON CONFLICT` merge of the provenance of an aggregate row: the first non-stub sighting wins,
 * else the first stub. The stored row is replaced only when it is a stub and the new one is not.
 */
function mergeProvenance(t: {
  confidence: PgColumn;
  method: PgColumn;
  adapter: PgColumn;
  adapterVersion: PgColumn;
}) {
  const takeNew = sql`${t.method} = ${STUB_METHOD} and ${excluded(t.method)} <> ${STUB_METHOD}`;
  const pick = (c: PgColumn) =>
    sql`case when ${takeNew} then ${excluded(c)} else ${c} end`;
  return {
    confidence: pick(t.confidence),
    method: pick(t.method),
    adapter: pick(t.adapter),
    adapterVersion: pick(t.adapterVersion),
  };
}

/** `excluded.<column>`: the value proposed by the INSERT of an upsert. */
function excluded(column: PgColumn): SQL {
  return sql.raw(`excluded."${column.name}"`);
}

/** True when any of the columns would change; the guard of every `DO UPDATE`. */
function anyChange(...columns: PgColumn[]): SQL {
  const parts = columns.map((c) => sql`${c} is distinct from ${excluded(c)}`);
  const any = sql.join(parts, sql` or `);
  return sql`(${any})`;
}

/** Filter of one chain (tenant, project, environment) on a table with the chain key columns. */
export function inChain(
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

/**
 * `ON CONFLICT DO UPDATE` of a per-trace row: `columns` and the provenance take the proposed
 * values, only when one would change.
 */
function replaceOnConflict(
  columns: Record<string, PgColumn>,
  prov: ReturnType<typeof replaceProv>,
) {
  return {
    set: {
      ...Object.fromEntries(
        Object.entries(columns).map(([key, c]) => [key, excluded(c)]),
      ),
      ...prov.set,
    },
    setWhere: anyChange(...Object.values(columns), ...prov.columns),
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
          ...aggColumns(d.prov),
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
          ...mergeProvenance(agent),
          ...mergeSummary(agent),
        },
      });
  }
}

async function upsertPrincipals(
  tx: TenantTx,
  chain: LedgerContext,
  drafts: readonly PrincipalDraft[],
): Promise<void> {
  const target = [
    principal.tenantId,
    principal.projectId,
    principal.environmentId,
    principal.userRef,
  ];
  // A draft without `kind` leaves the stored value alone (a new row gets the column default),
  // so it goes in its own statement without the column; a stub never has a kind.
  const withKind = drafts.flatMap((d) =>
    d.kind === undefined ? [] : [{ ...d, kind: d.kind }],
  );
  const withoutKind = drafts.filter((d) => d.kind === undefined);
  for (const part of chunks(withKind)) {
    await tx
      .insert(principal)
      .values(
        part.map((d) => ({
          ...keyOf(chain),
          userRef: d.userRef,
          kind: d.kind,
          ...aggColumns(d.prov),
        })),
      )
      .onConflictDoUpdate({
        target,
        set: {
          kind: excluded(principal.kind),
          ...mergeProvenance(principal),
          ...mergeSummary(principal),
        },
      });
  }
  for (const part of chunks(withoutKind)) {
    await tx
      .insert(principal)
      .values(
        part.map((d) => ({
          ...keyOf(chain),
          userRef: d.userRef,
          ...aggColumns(d.prov),
        })),
      )
      .onConflictDoUpdate({
        target,
        set: { ...mergeProvenance(principal), ...mergeSummary(principal) },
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
  principals: Map<string, number>,
): Promise<void> {
  for (const part of chunks(drafts)) {
    await tx
      .insert(conversation)
      .values(
        part.map((d) => ({
          ...keyOf(chain),
          conversationKey: d.conversationKey,
          ref: stableRef(chain.environmentId, d.conversationKey),
          principalId:
            d.userRef === undefined
              ? null
              : (principals.get(d.userRef) ?? null),
          title: d.title ?? null,
          firstSeen: d.firstSeen,
          lastSeen: d.lastSeen,
          ...aggColumns(d.prov),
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
          principalId: sql`coalesce(${excluded(conversation.principalId)}, ${conversation.principalId})`,
          title: sql`coalesce(${excluded(conversation.title)}, ${conversation.title})`,
          firstSeen: sql`least(${conversation.firstSeen}, ${excluded(conversation.firstSeen)})`,
          lastSeen: sql`greatest(${conversation.lastSeen}, ${excluded(conversation.lastSeen)})`,
          ...mergeProvenance(conversation),
          ...mergeSummary(conversation),
        },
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
  principals: Map<string, number>,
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
          ref: turnRef(d.traceId, d.rootSpanId),
          conversationId:
            d.conversationKey === undefined
              ? null
              : (conversations.get(d.conversationKey) ?? null),
          agentId:
            d.serviceName === undefined
              ? null
              : (agents.get(d.serviceName) ?? null),
          principalId:
            d.userRef === undefined
              ? null
              : (principals.get(d.userRef) ?? null),
          startedAt: d.startedAt ?? null,
          endedAt: d.endedAt ?? null,
          tokensIn: d.tokensIn ?? null,
          tokensOut: d.tokensOut ?? null,
          model: d.model ?? null,
          status: d.status ?? null,
          stepSpanRef: d.stepSpanRef ?? null,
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
          principalId: excluded(turn.principalId),
          startedAt: excluded(turn.startedAt),
          endedAt: excluded(turn.endedAt),
          tokensIn: excluded(turn.tokensIn),
          tokensOut: excluded(turn.tokensOut),
          model: excluded(turn.model),
          status: excluded(turn.status),
          stepSpanRef: excluded(turn.stepSpanRef),
          ...prov.set,
        },
        setWhere: anyChange(
          turn.conversationId,
          turn.agentId,
          turn.principalId,
          turn.startedAt,
          turn.endedAt,
          turn.tokensIn,
          turn.tokensOut,
          turn.model,
          turn.status,
          turn.stepSpanRef,
          ...prov.columns,
        ),
      });
  }
}

/** Key of a turn in the maps of `writeEntities`: its trace and root span. */
const turnKey = (traceId: string, rootSpanId: string) =>
  `${traceId}/${rootSpanId}`;

/** The turn a draft of `dedup` belongs to (its `turnSpanRef`); undefined when it has none. */
function turnIdOf(
  turnByKey: ReadonlyMap<string, number>,
  d: { traceId: string; turnSpanRef?: string },
): number | undefined {
  return d.turnSpanRef === undefined
    ? undefined
    : turnByKey.get(turnKey(d.traceId, d.turnSpanRef));
}

async function upsertToolCalls(
  tx: TenantTx,
  chain: LedgerContext,
  drafts: readonly ToolCallDraft[],
  turnByKey: ReadonlyMap<string, number>,
): Promise<void> {
  const prov = replaceProv(toolCall);
  const rows = drafts.flatMap((d) => {
    const turnId = turnIdOf(turnByKey, d);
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
          kind: d.kind,
          status: d.status ?? null,
          startedAt: d.startedAt ?? null,
          endedAt: d.endedAt ?? null,
          pairId: d.pairId ?? null,
          remote: d.remote,
          serverName: d.serverName ?? null,
          access: d.access ?? null,
          declaredOperation: d.declaredOperation ?? null,
          ...provColumns(d.prov),
        })),
      )
      .onConflictDoUpdate({
        target: [toolCall.turnId, toolCall.spanRef],
        set: {
          toolName: excluded(toolCall.toolName),
          side: excluded(toolCall.side),
          kind: excluded(toolCall.kind),
          status: excluded(toolCall.status),
          startedAt: excluded(toolCall.startedAt),
          endedAt: excluded(toolCall.endedAt),
          pairId: excluded(toolCall.pairId),
          remote: excluded(toolCall.remote),
          serverName: excluded(toolCall.serverName),
          access: excluded(toolCall.access),
          declaredOperation: excluded(toolCall.declaredOperation),
          ...prov.set,
        },
        setWhere: anyChange(
          toolCall.toolName,
          toolCall.side,
          toolCall.kind,
          toolCall.status,
          toolCall.startedAt,
          toolCall.endedAt,
          toolCall.pairId,
          toolCall.remote,
          toolCall.serverName,
          toolCall.access,
          toolCall.declaredOperation,
          ...prov.columns,
        ),
      });
  }
}

/**
 * Longest text of a call column in UTF-8 bytes: a btree entry holds about 2.7 KB and the
 * aggregation index has three of these columns, so a hostile value must not break it. The limit is
 * in bytes, not characters: CJK text is three bytes a character.
 */
const MAX_OPERATION_BYTES = 600;
const clip = (v: string | undefined): string | null =>
  v === undefined ? null : clipUtf8(v, MAX_OPERATION_BYTES);

/**
 * Writes the operations of the rebuilt traces (6-2 T7) and removes the ones a trace no longer
 * yields. An operation belongs to the tool call it ran in, to the turn of its trace, or to
 * neither (App calls). A row with a tool call always carries that tool call's turn.
 */
async function writeOperations(
  tx: TenantTx,
  chain: LedgerContext,
  traceIds: readonly string[],
  operations: readonly ResolvedOperation[],
  turnByKey: ReadonlyMap<string, number>,
  toolOf: (d: ResolvedOperation) => { id: number; turnId: number } | undefined,
): Promise<void> {
  const prov = replaceProv(callOperation);
  const rows = operations.map((d) => {
    const tool = toolOf(d);
    return {
      ...keyOf(chain),
      traceRef: d.traceId,
      spanRef: d.spanRef,
      turnId: tool?.turnId ?? turnIdOf(turnByKey, d) ?? null,
      stepSpanRef: d.stepSpanRef ?? null,
      toolCallId: tool?.id ?? null,
      llmCallRef: d.llmCallRef ?? null,
      serviceName: clip(d.serviceName),
      protocol: d.protocol,
      side: d.side,
      pairId: d.pairId ?? null,
      operation: clip(d.operation),
      scheme: clip(d.scheme),
      host: clip(d.host),
      port: d.port ?? null,
      target: clip(d.target),
      targetTemplate: clip(d.targetTemplate),
      templateDerived: d.templateDerived,
      system: clip(d.system),
      serverName: clip(d.serverName),
      statusCode: d.statusCode ?? null,
      status: d.status,
      declaredOperation: d.declaredOperation ?? null,
      access: d.access,
      accessBasis: d.accessBasis,
      protocolCall: d.protocolCall,
      modelTransport: d.modelTransport,
      mcpTransport: d.mcpTransport,
      startedAt: d.startedAt,
      endedAt: d.endedAt ?? null,
      ...provColumns(d.prov),
    };
  });
  const columns = {
    turnId: callOperation.turnId,
    stepSpanRef: callOperation.stepSpanRef,
    toolCallId: callOperation.toolCallId,
    llmCallRef: callOperation.llmCallRef,
    serviceName: callOperation.serviceName,
    protocol: callOperation.protocol,
    side: callOperation.side,
    pairId: callOperation.pairId,
    operation: callOperation.operation,
    scheme: callOperation.scheme,
    host: callOperation.host,
    port: callOperation.port,
    target: callOperation.target,
    targetTemplate: callOperation.targetTemplate,
    templateDerived: callOperation.templateDerived,
    system: callOperation.system,
    serverName: callOperation.serverName,
    statusCode: callOperation.statusCode,
    status: callOperation.status,
    declaredOperation: callOperation.declaredOperation,
    access: callOperation.access,
    accessBasis: callOperation.accessBasis,
    protocolCall: callOperation.protocolCall,
    modelTransport: callOperation.modelTransport,
    mcpTransport: callOperation.mcpTransport,
    startedAt: callOperation.startedAt,
    endedAt: callOperation.endedAt,
  };
  for (const part of chunks(rows)) {
    await tx
      .insert(callOperation)
      .values(part)
      .onConflictDoUpdate({
        target: [
          callOperation.tenantId,
          callOperation.projectId,
          callOperation.environmentId,
          callOperation.traceRef,
          callOperation.spanRef,
        ],
        ...replaceOnConflict(columns, prov),
      });
  }
  // Rows of these traces that the rebuild no longer yields (a span folded away, a trace that
  // changed turn): by `trace_ref`, so nothing of an old shape survives.
  const wanted = new Set(rows.map((r) => `${r.traceRef}/${r.spanRef}`));
  const stale: number[] = [];
  for (const part of chunks(traceIds, IN_CHUNK)) {
    const existing = await tx
      .select({
        id: callOperation.id,
        traceRef: callOperation.traceRef,
        spanRef: callOperation.spanRef,
      })
      .from(callOperation)
      .where(
        and(
          inChain(callOperation, chain),
          inArray(callOperation.traceRef, part),
        ),
      );
    for (const r of existing) {
      if (!wanted.has(`${r.traceRef}/${r.spanRef}`)) stale.push(r.id);
    }
  }
  await inSlices(stale, (slice) =>
    tx
      .delete(callOperation)
      .where(
        and(inChain(callOperation, chain), inArray(callOperation.id, slice)),
      ),
  );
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
          sourceKey: sourceKeyOf(d.declaredC1),
          contentHash: d.contentHash ?? null,
          textHash: d.textHash ?? null,
          verifiable: d.verifiable ?? true,
          identified: d.identified ?? true,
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
          sourceKey: excluded(contextItem.sourceKey),
          contentHash: excluded(contextItem.contentHash),
          textHash: excluded(contextItem.textHash),
          verifiable: excluded(contextItem.verifiable),
          identified: excluded(contextItem.identified),
          ...prov.set,
        },
        setWhere: anyChange(
          contextItem.kind,
          contextItem.itemRef,
          contextItem.score,
          contextItem.declaredC1,
          contextItem.sourceKey,
          contextItem.contentHash,
          contextItem.textHash,
          contextItem.verifiable,
          contextItem.identified,
          ...prov.columns,
        ),
      });
  }
}

/** Columns every observer event has in common. */
function observedColumns(d: ObservedEventDraft) {
  return {
    op: d.op,
    version: d.version,
    level: d.level,
    observedAt: d.observedAt,
    since: d.since,
    pollIntervalS: d.pollIntervalS,
    configVersion: d.configVersion,
    resync: d.resync,
    eventId: d.eventId,
    origin: d.origin,
  };
}

/**
 * Inserts the index and source events of the new spans. `event_id` is the idempotency key: an
 * observer re-sends a poll by design and the pipeline events have a key made of their span, so a
 * second event with the same id (any batch, any order) is a no-op. Only facts are stored: the
 * `insert` or `update` of a pipeline write, and whether a source read changed anything, are read
 * from the history by the readers, so the result does not depend on the order the spans arrive in.
 * A pipeline row that gets its C1 or text hash from a later span is completed. The deletes of a
 * whole document (a pipeline source event) are then expanded to the chunks live at that time.
 */
async function insertObserverEvents(
  tx: TenantTx,
  chain: LedgerContext,
  indexEvents: readonly IndexEventDraft[],
  sourceEvents: readonly SourceEventDraft[],
): Promise<void> {
  const indexRow = (d: IndexEventDraft) => ({
    ...keyOf(chain),
    indexName: d.indexName,
    chunkId: d.chunkId,
    ...observedColumns(d),
    textHash: d.textHash,
    sourceId: d.sourceId,
    sourceVersion: d.sourceVersion,
    sourceHash: d.sourceHash,
    idMode: d.idMode,
    chunkerVersion: d.chunkerVersion,
    embedModel: d.embedModel,
    ...provColumns(d.prov),
  });
  const observer = indexEvents.filter((d) => d.origin === "observer");
  const pipeline = indexEvents.filter((d) => d.origin === "pipeline");
  await insertIgnoringDuplicates(tx, indexEvent, observer.map(indexRow));
  // A pipeline write can arrive before the span that carries its C1: the row is completed.
  for (const part of chunks(pipeline)) {
    await tx
      .insert(indexEvent)
      .values(part.map(indexRow))
      .onConflictDoUpdate({
        target: [
          indexEvent.tenantId,
          indexEvent.projectId,
          indexEvent.environmentId,
          indexEvent.eventId,
        ],
        set: {
          level: sql`case when excluded.text_hash is not null then 'N2' else ${indexEvent.level} end`,
          textHash: sql`coalesce(${indexEvent.textHash}, excluded.text_hash)`,
          sourceId: sql`coalesce(${indexEvent.sourceId}, excluded.source_id)`,
          sourceVersion: sql`coalesce(${indexEvent.sourceVersion}, excluded.source_version)`,
          sourceHash: sql`coalesce(${indexEvent.sourceHash}, excluded.source_hash)`,
          idMode: sql`coalesce(${indexEvent.idMode}, excluded.id_mode)`,
          chunkerVersion: sql`coalesce(${indexEvent.chunkerVersion}, excluded.chunker_version)`,
          embedModel: sql`coalesce(${indexEvent.embedModel}, excluded.embed_model)`,
        },
        setWhere: sql`(${indexEvent.sourceId} is null and excluded.source_id is not null)
          or (${indexEvent.textHash} is null and excluded.text_hash is not null)
          or (${indexEvent.sourceVersion} is null and excluded.source_version is not null)
          or (${indexEvent.sourceHash} is null and excluded.source_hash is not null)`,
      });
  }
  await insertIgnoringDuplicates(
    tx,
    sourceEvent,
    sourceEvents.map((d) => ({
      ...keyOf(chain),
      sourceName: d.sourceName,
      sourceId: d.sourceId,
      kind: d.kind,
      traceRef: d.traceRef ?? null,
      spanRef: d.spanRef ?? null,
      dataSource: d.dataSource ?? null,
      recordId: d.recordId ?? null,
      ...observedColumns(d),
      sourceHash: d.sourceHash,
      etag: d.etag,
      lastModified: d.lastModified,
      size: d.size,
      ...provColumns(d.prov),
    })),
  );
  const touched = new Set<string>();
  for (const d of sourceEvents) {
    if (d.origin === "pipeline" && d.kind === "document" && d.op === "delete") {
      touched.add(d.sourceId);
    }
  }
  for (const d of pipeline) {
    if (d.sourceId !== undefined) touched.add(d.sourceId);
  }
  await expandDocumentDeletes(tx, chain, [...touched]);
}

/**
 * Sets the tool call (its span) each `data.write` record event ran in, for the traces rebuilt: a
 * write outside a tool, or in a trace that lost its turn, gets null. The event rows are insert
 * only (they come from the new spans of a batch), so this runs after them and after every rebuild.
 */
async function linkRecordWrites(
  tx: TenantTx,
  chain: LedgerContext,
  writes: readonly RecordWriteLink[],
): Promise<void> {
  for (const part of chunks(writes)) {
    const values = sql.join(
      part.map(
        (w) =>
          sql`(${w.traceId}, ${w.spanRef}, ${w.toolSpanRef ?? null}::text)`,
      ),
      sql`, `,
    );
    await tx.execute(sql`
      update source_event se set tool_span_ref = v.tool_span_ref
      from (values ${values}) as v(trace_ref, span_ref, tool_span_ref)
      where se.tenant_id = ${chain.tenantId} and se.project_id = ${chain.projectId}
        and se.environment_id = ${chain.environmentId} and se.kind = 'record'
        and se.trace_ref = v.trace_ref and se.span_ref = v.span_ref
        and se.tool_span_ref is distinct from v.tool_span_ref`);
  }
}

/**
 * A pipeline source delete (`ingest.delete` of a whole document) deletes every chunk of that
 * source in the index that was live at that moment. Run for the sources a batch touched, after its
 * writes and source events are stored, and idempotent (the event id of an expanded delete is the
 * source event and the chunk): a write that arrives late, before the delete, is deleted too, and one
 * written after it is not.
 */
async function expandDocumentDeletes(
  tx: TenantTx,
  chain: LedgerContext,
  sourceKeys: readonly string[],
): Promise<void> {
  for (const slice of chunks(sourceKeys, IN_CHUNK)) {
    const list = sql.join(
      slice.map((k) => sql`${k}`),
      sql`, `,
    );
    await tx.execute(sql`
      insert into index_event (tenant_id, project_id, environment_id, index_name, chunk_id, op,
        level, observed_at, resync, event_id, origin, source_id, source_version, confidence,
        method, adapter, adapter_version, evidence_ids)
      select sd.tenant_id, sd.project_id, sd.environment_id, sd.source_name, c.chunk_id,
        'delete', 'N1', sd.observed_at, false,
        'pipeline:docdelete:' || sd.id || ':' || md5(c.chunk_id), 'pipeline', sd.source_id,
        sd.version, sd.confidence, sd.method, sd.adapter, sd.adapter_version, sd.evidence_ids
      from source_event sd
      cross join lateral (
        select k.chunk_id from (
          select distinct e.chunk_id from index_event e
          where e.tenant_id = sd.tenant_id and e.project_id = sd.project_id
            and e.environment_id = sd.environment_id and e.index_name = sd.source_name
            and e.source_id = sd.source_id and e.origin = 'pipeline'
            and e.observed_at <= sd.observed_at) k
        join lateral (
          select p.op from index_event p
          where p.tenant_id = sd.tenant_id and p.project_id = sd.project_id
            and p.environment_id = sd.environment_id and p.index_name = sd.source_name
            and p.origin = 'pipeline'
            and p.chunk_id = k.chunk_id and p.observed_at <= sd.observed_at
          order by p.observed_at desc, p.id desc limit 1) l on true
        where l.op <> 'delete') c
      where sd.tenant_id = ${chain.tenantId} and sd.project_id = ${chain.projectId}
        and sd.environment_id = ${chain.environmentId} and sd.origin = 'pipeline'
        and sd.kind = 'document' and sd.op = 'delete' and sd.source_id in (${list})
      on conflict (tenant_id, project_id, environment_id, event_id) do nothing`);
  }
}

/** `INSERT ... ON CONFLICT DO NOTHING` of `rows` in statements of `CHUNK` rows. */
async function insertIgnoringDuplicates<T extends PgTable>(
  tx: TenantTx,
  table: T,
  rows: readonly T["$inferInsert"][],
): Promise<void> {
  for (const part of chunks(rows)) {
    await tx.insert(table).values(part).onConflictDoNothing();
  }
}

async function upsertSignals(
  tx: TenantTx,
  chain: LedgerContext,
  rows: readonly SignalAggregate[],
): Promise<void> {
  for (const part of chunks(rows)) {
    await tx
      .insert(environmentSignal)
      .values(
        part.map(({ draft, firstSeen, lastSeen }) => ({
          ...keyOf(chain),
          signal: draft.signal,
          firstSeen,
          lastSeen,
          ...aggColumns(draft.prov),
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
          ...mergeSummary(environmentSignal),
        },
      });
  }
}

type EntityKind = (typeof evidenceLink.entityKind.enumValues)[number];

/** Links per INSERT: six parameters each, far below the limit of one statement. */
const LINK_CHUNK = 2000;

/** Insert-only `evidence_link` rows of the aggregates of a batch: O(new spans). */
async function insertLinks(
  tx: TenantTx,
  chain: LedgerContext,
  kind: EntityKind,
  rows: readonly { entityId: number; seqs: readonly number[] }[],
): Promise<void> {
  const links = rows.flatMap((r) =>
    r.seqs.map((seq) => ({
      ...keyOf(chain),
      entityKind: kind,
      entityId: r.entityId,
      seq,
    })),
  );
  for (const part of chunks(links, LINK_CHUNK)) {
    await tx.insert(evidenceLink).values(part).onConflictDoNothing();
  }
}

async function signalIds(
  tx: TenantTx,
  chain: LedgerContext,
  signals: SignalKind[],
): Promise<Map<string, number>> {
  const out = new Map<string, number>();
  if (signals.length === 0) return out;
  const rows = await tx
    .select({ id: environmentSignal.id, signal: environmentSignal.signal })
    .from(environmentSignal)
    .where(
      and(
        inChain(environmentSignal, chain),
        inArray(environmentSignal.signal, signals),
      ),
    );
  for (const r of rows) out.set(r.signal, r.id);
  return out;
}

/** Runs `fn` over slices of `ids`, each as a comma-joined SQL list for an `IN (...)`. */
async function inSqlSlices(
  ids: readonly number[],
  fn: (list: SQL) => Promise<unknown>,
): Promise<void> {
  await inSlices(ids, (slice) =>
    fn(
      sql.join(
        slice.map((i) => sql`${i}`),
        sql`, `,
      ),
    ),
  );
}

/** Numbers the turns of the conversations by start time. Rewrites only the rows that move. */
async function renumberTurns(
  tx: TenantTx,
  chain: LedgerContext,
  conversationIdList: readonly number[],
): Promise<void> {
  await inSqlSlices(conversationIdList, async (ids) => {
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
  });
}

/**
 * The agent of a conversation is the agent of its latest turn that has one (the chosen turn of
 * its latest trace), so it never depends on which spans a batch happened to carry. Null when no
 * turn has an agent. Rewrites only the rows that change.
 */
async function deriveConversationAgents(
  tx: TenantTx,
  chain: LedgerContext,
  conversationIdList: readonly number[],
): Promise<void> {
  await inSqlSlices(conversationIdList, async (ids) => {
    await tx.execute(sql`
      update conversation c set agent_id = d.agent_id
      from (
        select cv.id, (
          select t.agent_id from turn t
          where t.tenant_id = cv.tenant_id and t.project_id = cv.project_id
            and t.environment_id = cv.environment_id and t.conversation_id = cv.id
            and t.agent_id is not null
          order by t.started_at desc nulls last, t.trace_id desc, t.root_span_id desc
          limit 1) as agent_id
        from conversation cv
        where cv.tenant_id = ${chain.tenantId} and cv.project_id = ${chain.projectId}
          and cv.environment_id = ${chain.environmentId} and cv.id in (${ids})
      ) d
      where c.id = d.id and c.tenant_id = ${chain.tenantId} and c.project_id = ${chain.projectId}
        and c.agent_id is distinct from d.agent_id`);
  });
}

/** Natural key of an artifact in the maps of `writeArtifactGraph`. */
const artifactKey = (kind: string, ref: string) => `${kind}\0${ref}`;

/**
 * Artifacts merged into the stored rows: the namespaces are united and sorted (byte order, the same
 * as the draft's), so the result does not depend on the order the batches arrive in. Returns the
 * ids by `artifactKey`.
 */
async function upsertArtifacts(
  tx: TenantTx,
  chain: LedgerContext,
  drafts: readonly ArtifactRowDraft[],
): Promise<Map<string, number>> {
  const united = sql`(select coalesce(array_agg(distinct n collate "C" order by n collate "C"), '{}'::text[]) from unnest(${artifact.namespaces} || ${excluded(artifact.namespaces)}) as n)`;
  for (const part of chunks(drafts)) {
    await tx
      .insert(artifact)
      .values(
        part.map((d) => ({
          ...keyOf(chain),
          kind: d.kind,
          artifactRef: d.ref,
          namespaces: d.namespaces,
          ...provenanceColumns(d.prov),
        })),
      )
      .onConflictDoUpdate({
        target: [
          artifact.tenantId,
          artifact.projectId,
          artifact.environmentId,
          artifact.kind,
          artifact.artifactRef,
        ],
        set: { namespaces: united },
        setWhere: sql`${artifact.namespaces} is distinct from ${united}`,
      });
  }
  const ids = new Map<string, number>();
  // The kind goes with the ref: the only index starts `(chain, kind, artifact_ref)`, a lookup by ref alone scans the environment.
  const kinds = [...new Set(drafts.map((d) => d.kind))];
  for (const part of chunks([...new Set(drafts.map((d) => d.ref))], IN_CHUNK)) {
    const rows = await tx
      .select({
        id: artifact.id,
        kind: artifact.kind,
        ref: artifact.artifactRef,
      })
      .from(artifact)
      .where(
        and(
          inChain(artifact, chain),
          inArray(artifact.kind, kinds),
          inArray(artifact.artifactRef, part),
        ),
      );
    for (const r of rows) ids.set(artifactKey(r.kind, r.ref), r.id);
  }
  return ids;
}

/**
 * Versions merged into the stored rows: the hash is the smallest ever declared (`least` ignores
 * nulls). Returns the ids by `artifactKey` + version key.
 */
async function upsertVersions(
  tx: TenantTx,
  chain: LedgerContext,
  drafts: readonly VersionRowDraft[],
  artifactIds: ReadonlyMap<string, number>,
): Promise<Map<string, number>> {
  const rows = drafts.flatMap((d) => {
    const artifactId = artifactIds.get(artifactKey(d.kind, d.ref));
    return artifactId === undefined
      ? []
      : [
          {
            ...keyOf(chain),
            artifactId,
            versionKey: d.versionKey,
            hash: d.hash ?? null,
            versionLabel: d.versionLabel ?? null,
            ...provenanceColumns(d.prov),
          },
        ];
  });
  const smallest = sql`least(${artifactVersion.hash} collate "C", ${excluded(artifactVersion.hash)} collate "C")`;
  for (const part of chunks(rows)) {
    await tx
      .insert(artifactVersion)
      .values(part)
      .onConflictDoUpdate({
        target: [artifactVersion.artifactId, artifactVersion.versionKey],
        set: {
          hash: smallest,
          versionLabel: sql`coalesce(${artifactVersion.versionLabel}, ${excluded(artifactVersion.versionLabel)})`,
        },
        setWhere: sql`${artifactVersion.hash} is distinct from ${smallest}
          or ${artifactVersion.versionLabel} is distinct from
            coalesce(${artifactVersion.versionLabel}, ${excluded(artifactVersion.versionLabel)})`,
      });
  }
  const ids = new Map<string, number>();
  for (const part of chunks(
    [...new Set(rows.map((r) => r.artifactId))],
    IN_CHUNK,
  )) {
    const found = await tx
      .select({
        id: artifactVersion.id,
        artifactId: artifactVersion.artifactId,
        versionKey: artifactVersion.versionKey,
      })
      .from(artifactVersion)
      .where(
        and(
          inChain(artifactVersion, chain),
          inArray(artifactVersion.artifactId, part),
        ),
      );
    for (const r of found) ids.set(`${r.artifactId}\0${r.versionKey}`, r.id);
  }
  return ids;
}

/**
 * Pipeline runs merged into the stored rows: the name and the parent are the smallest ever declared
 * (`least` ignores nulls), so the result does not depend on the order. Returns the ids by ref.
 */
async function upsertPipelines(
  tx: TenantTx,
  chain: LedgerContext,
  drafts: readonly PipelineRowDraft[],
): Promise<Map<string, number>> {
  const name = sql`least(${pipeline.name} collate "C", ${excluded(pipeline.name)} collate "C")`;
  const parent = sql`least(${pipeline.parentRef} collate "C", ${excluded(pipeline.parentRef)} collate "C")`;
  for (const part of chunks(drafts)) {
    await tx
      .insert(pipeline)
      .values(
        part.map((d) => ({
          ...keyOf(chain),
          pipelineRef: d.ref,
          ref: stableRef(chain.environmentId, d.ref),
          name: d.name ?? null,
          parentRef: d.parentRef ?? null,
          ...provenanceColumns(d.prov),
        })),
      )
      .onConflictDoUpdate({
        target: [
          pipeline.tenantId,
          pipeline.projectId,
          pipeline.environmentId,
          pipeline.pipelineRef,
        ],
        set: { name, parentRef: parent },
        setWhere: sql`${pipeline.name} is distinct from ${name}
          or ${pipeline.parentRef} is distinct from ${parent}`,
      });
  }
  const ids = new Map<string, number>();
  for (const part of chunks([...new Set(drafts.map((d) => d.ref))], IN_CHUNK)) {
    const rows = await tx
      .select({ id: pipeline.id, ref: pipeline.pipelineRef })
      .from(pipeline)
      .where(
        and(inChain(pipeline, chain), inArray(pipeline.pipelineRef, part)),
      );
    for (const r of rows) ids.set(r.ref, r.id);
  }
  return ids;
}

/** Steps of the rebuilt traces (per-trace rows): upserted by span, the ones a trace no longer yields are deleted with their edges. Returns the ids by `trace/span`. */
async function writeSteps(
  tx: TenantTx,
  chain: LedgerContext,
  traceIds: readonly string[],
  drafts: readonly StepDraft[],
  pipelineIds: ReadonlyMap<string, number>,
): Promise<Map<string, number>> {
  const prov = replaceProv(step);
  const columns = {
    name: step.name,
    kind: step.kind,
    status: step.status,
    attempt: step.attempt,
    startedAt: step.startedAt,
    endedAt: step.endedAt,
    serviceName: step.serviceName,
    pipelineId: step.pipelineId,
    parentSpanRef: step.parentSpanRef,
    declared: step.declared,
  };
  for (const part of chunks(drafts)) {
    await tx
      .insert(step)
      .values(
        part.map((d) => ({
          ...keyOf(chain),
          traceRef: d.traceId,
          spanRef: d.spanId,
          name: d.name,
          kind: d.kind,
          status: d.status,
          attempt: d.attempt ?? null,
          startedAt: d.startedAt,
          endedAt: d.endedAt ?? null,
          serviceName: d.serviceName,
          pipelineId:
            d.pipeline === undefined
              ? null
              : (pipelineIds.get(d.pipeline.ref) ?? null),
          parentSpanRef: d.parentSpanId ?? null,
          declared: Object.keys(d.declared).length === 0 ? null : d.declared,
          ...provColumns(d.prov),
        })),
      )
      .onConflictDoUpdate({
        target: [
          step.tenantId,
          step.projectId,
          step.environmentId,
          step.traceRef,
          step.spanRef,
        ],
        ...replaceOnConflict(columns, prov),
      });
  }
  const wanted = new Set(drafts.map((d) => `${d.traceId}/${d.spanId}`));
  const ids = new Map<string, number>();
  const stale: number[] = [];
  for (const part of chunks(traceIds, IN_CHUNK)) {
    const rows = await tx
      .select({ id: step.id, traceRef: step.traceRef, spanRef: step.spanRef })
      .from(step)
      .where(and(inChain(step, chain), inArray(step.traceRef, part)));
    for (const r of rows) {
      const key = `${r.traceRef}/${r.spanRef}`;
      if (wanted.has(key)) ids.set(key, r.id);
      else stale.push(r.id);
    }
  }
  await inSlices(stale, (slice) =>
    tx.delete(step).where(and(inChain(step, chain), inArray(step.id, slice))),
  );
  return ids;
}

/** Edges of the rebuilt traces (per-trace rows): new ones inserted, the ones a trace no longer yields deleted. */
async function writeEdges(
  tx: TenantTx,
  chain: LedgerContext,
  traceIds: readonly string[],
  drafts: readonly EdgeDraft[],
  stepIds: ReadonlyMap<string, number>,
  versionIdOf: (v: VersionRef) => number | undefined,
): Promise<void> {
  const rows = drafts.flatMap((d) => {
    const input = d.input === undefined ? null : (versionIdOf(d.input) ?? null);
    const output =
      d.output === undefined ? null : (versionIdOf(d.output) ?? null);
    const stepId =
      d.stepSpanId === undefined
        ? null
        : (stepIds.get(`${d.traceId}/${d.stepSpanId}`) ?? null);
    if (
      (d.input !== undefined && input === null) ||
      (d.output !== undefined && output === null) ||
      (d.stepSpanId !== undefined && stepId === null)
    ) {
      return [];
    }
    return [
      {
        ...keyOf(chain),
        traceRef: d.traceId,
        spanRef: d.spanId,
        stepId,
        inputVersionId: input,
        outputVersionId: output,
        linkConfidence: d.link,
        ...provColumns(d.prov),
      },
    ];
  });
  const edgeKey = (r: {
    traceRef: string;
    spanRef: string;
    inputVersionId: number | null;
    outputVersionId: number | null;
  }) => `${r.traceRef}/${r.spanRef}/${r.inputVersionId}/${r.outputVersionId}`;
  // One row per key: `ON CONFLICT DO UPDATE` cannot touch a row twice in a statement. A declared edge beats an unobserved one.
  const byKey = new Map<string, (typeof rows)[number]>();
  for (const r of rows) {
    const known = byKey.get(edgeKey(r));
    if (known === undefined || known.linkConfidence === "unobserved") {
      byKey.set(edgeKey(r), r);
    }
  }
  const unique = [...byKey.values()];
  const wanted = new Set(byKey.keys());
  const stale: number[] = [];
  for (const part of chunks(traceIds, IN_CHUNK)) {
    const existing = await tx
      .select({
        id: artifactEdge.id,
        traceRef: artifactEdge.traceRef,
        spanRef: artifactEdge.spanRef,
        inputVersionId: artifactEdge.inputVersionId,
        outputVersionId: artifactEdge.outputVersionId,
      })
      .from(artifactEdge)
      .where(
        and(inChain(artifactEdge, chain), inArray(artifactEdge.traceRef, part)),
      );
    for (const r of existing) if (!wanted.has(edgeKey(r))) stale.push(r.id);
  }
  await inSlices(stale, (slice) =>
    tx
      .delete(artifactEdge)
      .where(
        and(inChain(artifactEdge, chain), inArray(artifactEdge.id, slice)),
      ),
  );
  // The key is `NULLS NOT DISTINCT`, which `ON CONFLICT (columns)` infers. A row that exists is
  // refreshed: its step, confidence and provenance follow the latest rebuild.
  for (const part of chunks(unique)) {
    await tx
      .insert(artifactEdge)
      .values(part)
      .onConflictDoUpdate({
        target: [
          artifactEdge.tenantId,
          artifactEdge.projectId,
          artifactEdge.environmentId,
          artifactEdge.traceRef,
          artifactEdge.spanRef,
          artifactEdge.inputVersionId,
          artifactEdge.outputVersionId,
        ],
        ...replaceOnConflict(
          {
            stepId: artifactEdge.stepId,
            linkConfidence: artifactEdge.linkConfidence,
          },
          replaceProv(artifactEdge),
        ),
      });
  }
}

/** The provenance graph of the rebuilt traces (7-1): aggregates first, then the per-trace rows that point at them. */
async function writeArtifactGraph(
  tx: TenantTx,
  chain: LedgerContext,
  traceIds: readonly string[],
  graph: ArtifactGraph,
): Promise<void> {
  const pipelineIds = await upsertPipelines(tx, chain, graph.pipelines);
  const artifactIds = await upsertArtifacts(tx, chain, graph.artifacts);
  const versionIds = await upsertVersions(
    tx,
    chain,
    graph.versions,
    artifactIds,
  );
  const stepIds = await writeSteps(
    tx,
    chain,
    traceIds,
    graph.steps,
    pipelineIds,
  );
  await writeEdges(tx, chain, traceIds, graph.edges, stepIds, (v) => {
    const artifactId = artifactIds.get(artifactKey(v.kind, v.ref));
    return artifactId === undefined
      ? undefined
      : versionIds.get(`${artifactId}\0${v.versionKey}`);
  });
}

/** The turns stored for `traceIds`: id, key and conversation. */
async function turnsOfTraces(
  tx: TenantTx,
  chain: LedgerContext,
  traceIds: readonly string[],
): Promise<
  {
    id: number;
    traceId: string;
    rootSpanId: string;
    conversationId: number | null;
  }[]
> {
  const rows = [];
  for (const part of chunks(traceIds, IN_CHUNK)) {
    rows.push(
      ...(await tx
        .select({
          id: turn.id,
          traceId: turn.traceId,
          rootSpanId: turn.rootSpanId,
          conversationId: turn.conversationId,
        })
        .from(turn)
        .where(and(inChain(turn, chain), inArray(turn.traceId, part)))),
    );
  }
  return rows;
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
  graph: ArtifactGraph,
): Promise<void> {
  const agents = aggregateAgents(aggregate.agents);
  const principals = aggregatePrincipals(aggregate.principals);
  const conversations = aggregateConversations(aggregate.conversations);

  const signals = aggregateSignals(aggregate.signals);

  // Conversations the touched turns belong to now; their numbering changes if a turn moves or
  // disappears. Conversations are never deleted here: they exist because the ledger mentions
  // them, whatever happens to their turns (only `resetNormalization` removes them).
  const priorTurns = await turnsOfTraces(tx, chain, traceIds);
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
        ...agents.map((a) => a.serviceName),
        ...trace.turns.map((t) => t.serviceName),
      ].filter((n): n is string => n !== undefined),
    ),
  ]);
  const principalIdMap = await principalIds(tx, chain, [
    ...new Set(
      [
        ...principals.map((p) => p.userRef),
        ...conversations.map((c) => c.userRef),
        ...trace.turns.map((t) => t.userRef),
      ].filter((r): r is string => r !== undefined),
    ),
  ]);
  await upsertConversations(tx, chain, conversations, principalIdMap);
  const conversationIdMap = await conversationIds(tx, chain, [
    ...new Set([
      ...conversations.map((c) => c.conversationKey),
      ...trace.turns.flatMap((t) =>
        t.conversationKey === undefined ? [] : [t.conversationKey],
      ),
    ]),
  ]);
  await upsertTurns(
    tx,
    chain,
    trace.turns,
    conversationIdMap,
    agentIdMap,
    principalIdMap,
  );

  // Ids of the turns of these traces (one per trace after `dedup`).
  const turnRows = await turnsOfTraces(tx, chain, traceIds);
  const turnIdByKey = new Map(
    turnRows.map((r) => [turnKey(r.traceId, r.rootSpanId), r.id]),
  );
  const turnByKey = new Map<string, number>();
  for (const t of trace.turns) {
    const key = turnKey(t.traceId, t.rootSpanId);
    const id = turnIdByKey.get(key);
    if (id !== undefined) turnByKey.set(key, id);
  }
  const keptTurns = new Set(turnByKey.values());
  const keptTurnList = [...keptTurns];

  await upsertToolCalls(tx, chain, trace.toolCalls, turnByKey);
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
  const toolIdOfTool = (d: {
    traceId: string;
    spanRef: string;
    turnSpanRef?: string;
  }) => {
    const turnId = turnIdOf(turnByKey, d);
    return turnId === undefined
      ? undefined
      : toolIdByKey.get(`${turnId}/${d.spanRef}`);
  };
  const toolIdOfItem = (d: ContextItemDraft) =>
    toolIdOfTool({
      traceId: d.traceId,
      spanRef: d.toolSpanRef,
      ...(d.turnSpanRef === undefined ? {} : { turnSpanRef: d.turnSpanRef }),
    });
  await upsertContextItems(tx, chain, trace.contextItems, toolIdOfItem);
  // Operations before the stale tool calls and turns go: a row re-pointed here is not cascaded.
  const toolRowByKey = new Map(
    toolRows.map((r) => [`${r.turnId}/${r.ref}`, r]),
  );
  await writeOperations(
    tx,
    chain,
    traceIds,
    trace.operations,
    turnByKey,
    (d) => {
      const turnId = turnIdOf(turnByKey, d);
      if (turnId === undefined || d.toolSpanRef === undefined) return undefined;
      return toolRowByKey.get(`${turnId}/${d.toolSpanRef}`);
    },
  );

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
  const staleItems = itemRows
    .filter((r) => !wantedItems.has(`${r.toolCallId}/${r.rank}`))
    .map((r) => r.id);
  const staleTools = toolRows
    .filter((r) => !wantedTools.has(r.id))
    .map((r) => r.id);
  const staleTurns = turnRows
    .filter((r) => !keptTurns.has(r.id))
    .map((r) => r.id);
  await inSlices(staleItems, (slice) =>
    tx
      .delete(contextItem)
      .where(and(inChain(contextItem, chain), inArray(contextItem.id, slice))),
  );
  await inSlices(staleTools, (slice) =>
    tx
      .delete(toolCall)
      .where(and(inChain(toolCall, chain), inArray(toolCall.id, slice))),
  );
  await inSlices(staleTurns, (slice) =>
    tx.delete(turn).where(and(inChain(turn, chain), inArray(turn.id, slice))),
  );

  // Numbering of every conversation a touched turn was or is in.
  const affected = new Set(priorConversations);
  for (const t of trace.turns) {
    const id =
      t.conversationKey === undefined
        ? undefined
        : conversationIdMap.get(t.conversationKey);
    if (id !== undefined) affected.add(id);
  }
  await renumberTurns(tx, chain, [...affected]);
  await deriveConversationAgents(tx, chain, [...affected]);
  await insertObserverEvents(
    tx,
    chain,
    aggregate.indexEvents,
    aggregate.sourceEvents,
  );
  await linkRecordWrites(tx, chain, trace.recordWrites);
  await writeArtifactGraph(tx, chain, traceIds, graph);
  await upsertSignals(tx, chain, signals);
  if (traceIds.length > 0) await deriveSignals(tx, chain, traceIds);

  // "Why": one insert-only link per new span that mentions each aggregate row.
  const links = <T>(
    drafts: readonly (T & { prov: Provenance })[],
    idOf: (d: T) => number | undefined,
  ) =>
    drafts.flatMap((d) => {
      const entityId = idOf(d);
      return entityId === undefined
        ? []
        : [{ entityId, seqs: d.prov.evidenceSeqs }];
    });
  await insertLinks(
    tx,
    chain,
    "agent",
    links(agents, (d) => agentIdMap.get(d.serviceName)),
  );
  await insertLinks(
    tx,
    chain,
    "principal",
    links(principals, (d) => principalIdMap.get(d.userRef)),
  );
  await insertLinks(
    tx,
    chain,
    "conversation",
    links(conversations, (d) => conversationIdMap.get(d.conversationKey)),
  );
  const signalIdMap = await signalIds(
    tx,
    chain,
    signals.map((s) => s.draft.signal),
  );
  await insertLinks(
    tx,
    chain,
    "environment_signal",
    links(
      signals.map((s) => s.draft),
      (d) => signalIdMap.get(d.signal),
    ),
  );
}
