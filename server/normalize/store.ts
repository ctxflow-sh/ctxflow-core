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
import { and, desc, eq, inArray, sql, type SQL } from "drizzle-orm";
import type { PgColumn, PgTable } from "drizzle-orm/pg-core";
import {
  agent,
  contextItem,
  conversation,
  environmentSignal,
  evidenceLink,
  indexEvent,
  principal,
  sourceEvent,
  toolCall,
  turn,
  usageAssessment,
  usageUnevaluated,
} from "../db/schema";
import type { LedgerContext } from "../ledger";
import type { TenantTx } from "../utils/tenant";
import {
  aggregateAgents,
  aggregateConversations,
  aggregatePrincipals,
  aggregateSignals,
  type SignalAggregate,
} from "./aggregate";
import { unionSeqs } from "./evidence";
import { boundKey, sourceKeyOf } from "./keys";
import { count, logEvent } from "./metrics";
import { deriveSignals } from "./signals";
import {
  dedupUnevaluated,
  dedupUsage,
  unevaluatedKey,
  usageKey,
} from "./usage";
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
  type SignalKind,
  type SourceEventDraft,
  type ToolCallDraft,
  type TurnDraft,
  type UnevaluatedDraft,
  type UsageDraft,
} from "./types";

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

/** The `source_*` columns (the span a usage row was read from) and the provenance columns. */
function sourceColumns(d: {
  traceId: string;
  spanRef: string;
  startedAt: Date;
  prov: Provenance;
}) {
  return {
    sourceTraceId: d.traceId,
    sourceSpanRef: d.spanRef,
    sourceStartedAt: d.startedAt,
    ...provColumns(d.prov),
  };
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
          principalId:
            d.userRef === undefined
              ? null
              : (principals.get(d.userRef) ?? null),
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
          kind: d.kind,
          status: d.status ?? null,
          startedAt: d.startedAt ?? null,
          endedAt: d.endedAt ?? null,
          pairId: d.pairId ?? null,
          remote: d.remote,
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

/** Newer-or-equal source of a usage row: the `source_*` tuple orders like `compareSources`. */
const sourceNotOlder = sql`(excluded.source_started_at, excluded.source_trace_id, excluded.source_span_ref)
  >= (${usageAssessment.sourceStartedAt}, ${usageAssessment.sourceTraceId}, ${usageAssessment.sourceSpanRef})`;

/**
 * Upserts the usage rows (already one per natural key). `turn_id` and `context_item_id` are not
 * written here: `resolveUsage` sets them. A stored row is replaced only by a span that is not
 * older than its source, and only when a value would change.
 */
async function upsertUsage(
  tx: TenantTx,
  chain: LedgerContext,
  drafts: readonly UsageDraft[],
): Promise<void> {
  const prov = replaceProv(usageAssessment);
  const u = usageAssessment;
  for (const part of chunks(drafts)) {
    await tx
      .insert(u)
      .values(
        part.map((d) => ({
          ...keyOf(chain),
          turnTraceId: d.turnTraceId,
          turnSpanRef: d.turnSpanRef ?? null,
          itemRef: d.itemRef,
          scoringMethod: d.scoringMethod,
          score: d.score ?? null,
          threshold: d.threshold ?? null,
          used: d.used,
          complete: d.complete ?? null,
          ...sourceColumns(d),
        })),
      )
      .onConflictDoUpdate({
        target: [
          u.tenantId,
          u.projectId,
          u.environmentId,
          u.turnTraceId,
          u.itemRef,
          u.scoringMethod,
        ],
        set: {
          turnSpanRef: excluded(u.turnSpanRef),
          score: excluded(u.score),
          threshold: excluded(u.threshold),
          used: excluded(u.used),
          complete: excluded(u.complete),
          sourceTraceId: excluded(u.sourceTraceId),
          sourceSpanRef: excluded(u.sourceSpanRef),
          sourceStartedAt: excluded(u.sourceStartedAt),
          ...prov.set,
        },
        setWhere: and(
          sourceNotOlder,
          anyChange(
            u.turnSpanRef,
            u.score,
            u.threshold,
            u.used,
            u.complete,
            u.sourceTraceId,
            u.sourceSpanRef,
            u.sourceStartedAt,
            ...prov.columns,
          ),
        ),
      });
  }
}

/**
 * Deletes the usage rows read from the given source traces that those traces no longer yield
 * (`raw` are all their drafts, before the choice among spans of one key).
 */
async function deleteStaleUsage(
  tx: TenantTx,
  chain: LedgerContext,
  sourceTraces: readonly string[],
  raw: readonly UsageDraft[],
): Promise<void> {
  const wanted = new Set(raw.map(usageKey));
  const stale: number[] = [];
  for (const part of chunks(sourceTraces, IN_CHUNK)) {
    const rows = await tx
      .select({
        id: usageAssessment.id,
        turnTraceId: usageAssessment.turnTraceId,
        itemRef: usageAssessment.itemRef,
        scoringMethod: usageAssessment.scoringMethod,
      })
      .from(usageAssessment)
      .where(
        and(
          inChain(usageAssessment, chain),
          inArray(usageAssessment.sourceTraceId, part),
        ),
      );
    for (const r of rows) {
      if (!wanted.has(usageKey(r))) stale.push(r.id);
    }
  }
  await inSlices(stale, (slice) =>
    tx
      .delete(usageAssessment)
      .where(
        and(
          inChain(usageAssessment, chain),
          inArray(usageAssessment.id, slice),
        ),
      ),
  );
}

/**
 * Upserts the `usage_unevaluated` rows (already one per turn trace and reason). A stored row is
 * replaced only by a span that is not older than its source, and only when a value would change.
 */
async function upsertUnevaluated(
  tx: TenantTx,
  chain: LedgerContext,
  drafts: readonly UnevaluatedDraft[],
): Promise<void> {
  const prov = replaceProv(usageUnevaluated);
  const u = usageUnevaluated;
  const notOlder = sql`(excluded.source_started_at, excluded.source_trace_id, excluded.source_span_ref)
    >= (${u.sourceStartedAt}, ${u.sourceTraceId}, ${u.sourceSpanRef})`;
  for (const part of chunks(drafts)) {
    await tx
      .insert(u)
      .values(
        part.map((d) => ({
          ...keyOf(chain),
          turnTraceId: d.turnTraceId,
          reason: d.reason,
          skippedItems: d.skippedItems,
          ...sourceColumns(d),
        })),
      )
      .onConflictDoUpdate({
        target: [
          u.tenantId,
          u.projectId,
          u.environmentId,
          u.turnTraceId,
          u.reason,
        ],
        set: {
          skippedItems: excluded(u.skippedItems),
          sourceTraceId: excluded(u.sourceTraceId),
          sourceSpanRef: excluded(u.sourceSpanRef),
          sourceStartedAt: excluded(u.sourceStartedAt),
          ...prov.set,
        },
        setWhere: and(
          notOlder,
          anyChange(
            u.skippedItems,
            u.sourceTraceId,
            u.sourceSpanRef,
            u.sourceStartedAt,
            ...prov.columns,
          ),
        ),
      });
  }
}

/** Deletes the `usage_unevaluated` rows of the source traces that those traces no longer yield. */
async function deleteStaleUnevaluated(
  tx: TenantTx,
  chain: LedgerContext,
  sourceTraces: readonly string[],
  raw: readonly UnevaluatedDraft[],
): Promise<void> {
  const wanted = new Set(raw.map(unevaluatedKey));
  const stale: number[] = [];
  const u = usageUnevaluated;
  for (const part of chunks(sourceTraces, IN_CHUNK)) {
    const rows = await tx
      .select({ id: u.id, turnTraceId: u.turnTraceId, reason: u.reason })
      .from(u)
      .where(and(inChain(u, chain), inArray(u.sourceTraceId, part)));
    for (const r of rows) {
      if (!wanted.has(unevaluatedKey(r))) stale.push(r.id);
    }
  }
  await inSlices(stale, (slice) =>
    tx.delete(u).where(and(inChain(u, chain), inArray(u.id, slice))),
  );
}

/** Rows the normalizer is about to delete; usage rows that point at them are cleared first. */
interface Doomed {
  turns: readonly number[];
  tools: readonly number[];
  items: readonly number[];
}

/**
 * Nulls the references of usage rows to turns, tool calls and items that are about to be deleted
 * (the composite foreign keys have no `SET NULL` action); `resolveUsage` points them again.
 */
async function clearUsageRefs(
  tx: TenantTx,
  chain: LedgerContext,
  doomed: Doomed,
): Promise<void> {
  const u = usageAssessment;
  await inSlices(doomed.turns, (slice) =>
    tx
      .update(u)
      .set({ turnId: null, contextItemId: null })
      .where(and(inChain(u, chain), inArray(u.turnId, slice))),
  );
  await inSlices(doomed.tools, (slice) =>
    tx
      .update(u)
      .set({ contextItemId: null })
      .where(
        and(
          inChain(u, chain),
          inArray(
            u.contextItemId,
            tx
              .select({ id: contextItem.id })
              .from(contextItem)
              .where(
                and(
                  inChain(contextItem, chain),
                  inArray(contextItem.toolCallId, slice),
                ),
              ),
          ),
        ),
      ),
  );
  await inSlices(doomed.items, (slice) =>
    tx
      .update(u)
      .set({ contextItemId: null })
      .where(and(inChain(u, chain), inArray(u.contextItemId, slice))),
  );
}

/**
 * Points the usage rows of the given turn traces at their turn and context item: the turn of the
 * trace, and the item of that turn whose `item_ref` equals the row's (the first by tool call span
 * id, then rank, so the choice does not depend on database ids). Both are null when unknown.
 * Rewrites only the rows that change.
 */
async function resolveUsage(
  tx: TenantTx,
  chain: LedgerContext,
  turnTraces: readonly string[],
): Promise<void> {
  for (const part of chunks(turnTraces, IN_CHUNK)) {
    const list = sql.join(
      part.map((t) => sql`${t}`),
      sql`, `,
    );
    await tx.execute(sql`
      with r as (
        select u.id, t.id as turn_id, (
          select i.id from context_item i join tool_call c on c.id = i.tool_call_id
          where c.turn_id = t.id and i.item_ref = u.item_ref
            and c.tenant_id = ${chain.tenantId} and c.project_id = ${chain.projectId}
            and i.tenant_id = ${chain.tenantId} and i.project_id = ${chain.projectId}
          order by c.span_ref, i.rank limit 1) as item_id
        from usage_assessment u
        left join lateral (
          select x.id from turn x
          where x.tenant_id = u.tenant_id and x.project_id = u.project_id
            and x.environment_id = u.environment_id and x.trace_id = u.turn_trace_id
          order by x.root_span_id limit 1) t on true
        where u.tenant_id = ${chain.tenantId} and u.project_id = ${chain.projectId}
          and u.environment_id = ${chain.environmentId} and u.turn_trace_id in (${list}))
      update usage_assessment u set turn_id = r.turn_id, context_item_id = r.item_id
      from r
      where u.id = r.id and u.tenant_id = ${chain.tenantId} and u.project_id = ${chain.projectId}
        and (u.turn_id is distinct from r.turn_id
          or u.context_item_id is distinct from r.item_id)`);
    const [open] = await tx.execute<{ no_turn: string; no_item: string }>(sql`
      select count(*) filter (where turn_id is null)::text as no_turn,
        count(*) filter (where turn_id is not null and context_item_id is null)::text as no_item
      from usage_assessment
      where tenant_id = ${chain.tenantId} and project_id = ${chain.projectId}
        and environment_id = ${chain.environmentId} and turn_trace_id in (${list})`);
    const noTurn = Number(open?.no_turn ?? 0);
    const noItem = Number(open?.no_item ?? 0);
    if (noTurn + noItem > 0) {
      count("usage_unresolved_turn", noTurn);
      count("usage_unresolved_item", noItem);
      logEvent("normalize.usage_unresolved", {
        tenantId: chain.tenantId,
        projectId: chain.projectId,
        environmentId: chain.environmentId,
        withoutTurn: noTurn,
        withoutItem: noItem,
      });
    }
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
 * Inserts the observer events of the new spans. `event_id` is the observer's idempotency key:
 * the edge re-sends a poll by design, so a second span with the same id (any batch, any order)
 * is a no-op and the first one keeps its evidence.
 */
async function insertObserverEvents(
  tx: TenantTx,
  chain: LedgerContext,
  indexEvents: readonly IndexEventDraft[],
  sourceEvents: readonly SourceEventDraft[],
): Promise<void> {
  // Deletes of a document go last: they expand to the chunks the same batch just wrote.
  const pipeline = indexEvents.filter((d) => d.origin === "pipeline");
  const observer = indexEvents.filter((d) => d.origin === "observer");
  await writeIndexEvents(
    tx,
    chain,
    observer,
    pipeline.filter((d) => d.chunkId !== ""),
  );
  await writeIndexEvents(
    tx,
    chain,
    [],
    pipeline.filter((d) => d.chunkId === ""),
  );
  const sourceRows = await changedPipelineSources(
    tx,
    chain,
    sourceEvents.filter((d) => d.origin === "pipeline"),
  );
  await insertIgnoringDuplicates(
    tx,
    sourceEvent,
    [...sourceEvents.filter((d) => d.origin === "observer"), ...sourceRows].map(
      (d) => ({
        ...keyOf(chain),
        sourceName: d.sourceName,
        sourceId: d.sourceId,
        ...observedColumns(d),
        sourceHash: d.sourceHash,
        etag: d.etag,
        lastModified: d.lastModified,
        size: d.size,
        ...provColumns(d.prov),
      }),
    ),
  );
}

/** Writes observer events and pipeline events (with their op, completing rows that exist). */
async function writeIndexEvents(
  tx: TenantTx,
  chain: LedgerContext,
  observerDrafts: readonly IndexEventDraft[],
  pipelineDrafts: readonly IndexEventDraft[],
): Promise<void> {
  const indexRows = await withPipelineOps(
    tx,
    chain,
    observerDrafts,
    pipelineDrafts,
  );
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
  const observed = indexRows.filter((d) => d.origin === "observer");
  await insertIgnoringDuplicates(tx, indexEvent, observed.map(indexRow));
  // A pipeline write can arrive before the span that carries its C1: the row is completed.
  for (const part of chunks(indexRows.filter((d) => d.origin === "pipeline"))) {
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
          textHash: sql`coalesce(${indexEvent.textHash}, excluded.text_hash)`,
          sourceId: sql`coalesce(${indexEvent.sourceId}, excluded.source_id)`,
          sourceVersion: sql`coalesce(${indexEvent.sourceVersion}, excluded.source_version)`,
          sourceHash: sql`coalesce(${indexEvent.sourceHash}, excluded.source_hash)`,
          idMode: sql`coalesce(${indexEvent.idMode}, excluded.id_mode)`,
          chunkerVersion: sql`coalesce(${indexEvent.chunkerVersion}, excluded.chunker_version)`,
          embedModel: sql`coalesce(${indexEvent.embedModel}, excluded.embed_model)`,
        },
        setWhere: sql`(${indexEvent.sourceId} is null and excluded.source_id is not null)
          or (${indexEvent.textHash} is null and excluded.text_hash is not null)`,
      });
  }
}

/** Orders events by the text of their time (RFC 3339 UTC with microseconds sorts as time). */
function byObservedAt(
  a: { observedAt: string },
  b: { observedAt: string },
): number {
  return a.observedAt.localeCompare(b.observedAt);
}

/** `update` for a write of a chunk that already has an event, else `insert`; a delete stays. */
function pipelineOp(op: "insert" | "update" | "delete", known: boolean) {
  if (op === "delete") return op;
  return known ? "update" : "insert";
}

/**
 * The pipeline writes with their op: `update` when the chunk already has an event (in the table
 * or earlier in this batch), else `insert`; a delete stays a delete. Returns the observer events
 * and the pipeline events together.
 */
async function withPipelineOps(
  tx: TenantTx,
  chain: LedgerContext,
  observer: readonly IndexEventDraft[],
  pipelineDrafts: readonly IndexEventDraft[],
): Promise<IndexEventDraft[]> {
  let pipeline = pipelineDrafts;
  const seen = new Set<string>();
  pipeline = await expandSourceDeletes(tx, chain, pipeline);
  const wanted = [...new Set(pipeline.map((d) => d.chunkId))];
  await inSlices(
    wanted.map((_, i) => i),
    async (slice) => {
      const ids = slice.flatMap((i) => wanted[i] ?? []);
      const rows = await tx
        .selectDistinct({
          indexName: indexEvent.indexName,
          chunkId: indexEvent.chunkId,
        })
        .from(indexEvent)
        .where(
          and(inChain(indexEvent, chain), inArray(indexEvent.chunkId, ids)),
        );
      for (const r of rows) seen.add(`${r.indexName}\0${r.chunkId}`);
    },
  );
  const ordered = [...pipeline].sort(byObservedAt);
  const resolved = ordered.map((d): IndexEventDraft => {
    const key = `${d.indexName}\0${d.chunkId}`;
    const op = pipelineOp(d.op, seen.has(key));
    seen.add(key);
    return { ...d, op };
  });
  return [...observer, ...resolved];
}

/**
 * A delete that names a document (`chunkId` empty) becomes one delete per chunk of that source
 * that is live in the index at that time. A document with no live chunk gives none.
 */
async function expandSourceDeletes(
  tx: TenantTx,
  chain: LedgerContext,
  drafts: readonly IndexEventDraft[],
): Promise<IndexEventDraft[]> {
  const out: IndexEventDraft[] = [];
  for (const d of drafts) {
    if (d.chunkId !== "" || d.sourceId === undefined) {
      out.push(d);
      continue;
    }
    const rows = await tx.execute<{ chunk_id: string }>(sql`
      select c.chunk_id from (
        select distinct e.chunk_id from index_event e
        where e.tenant_id = ${chain.tenantId} and e.project_id = ${chain.projectId}
          and e.environment_id = ${chain.environmentId} and e.index_name = ${d.indexName}
          and e.source_id = ${d.sourceId} and e.observed_at <= ${d.observedAt}::timestamptz) c
      join lateral (
        select p.op from index_event p
        where p.tenant_id = ${chain.tenantId} and p.project_id = ${chain.projectId}
          and p.environment_id = ${chain.environmentId} and p.index_name = ${d.indexName}
          and p.chunk_id = c.chunk_id and p.observed_at <= ${d.observedAt}::timestamptz
        order by p.observed_at desc, p.id desc limit 1) l on true
      where l.op <> 'delete'`);
    for (const r of rows) {
      out.push({
        ...d,
        chunkId: r.chunk_id,
        eventId: boundKey(`${d.eventId}${r.chunk_id}`),
      });
    }
  }
  return out;
}

/**
 * The reads of a source by the pipeline that changed something. The pipeline reads every source on
 * every run, changed or not; only a new version or hash is an event (the signal S10 keeps the
 * last read). Compared with the newest earlier event of the source, or the previous read of this
 * batch; the first is an `insert`, a change an `update`.
 */
async function changedPipelineSources(
  tx: TenantTx,
  chain: LedgerContext,
  drafts: readonly SourceEventDraft[],
): Promise<SourceEventDraft[]> {
  if (drafts.length === 0) return [];
  const last = new Map<
    string,
    { version: string | null; hash: string | null; deleted: boolean }
  >();
  const ids = [...new Set(drafts.map((d) => d.sourceId))];
  await inSlices(
    ids.map((_, i) => i),
    async (slice) => {
      const wanted = slice.flatMap((i) => ids[i] ?? []);
      const rows = await tx
        .selectDistinctOn([sourceEvent.sourceName, sourceEvent.sourceId], {
          sourceName: sourceEvent.sourceName,
          sourceId: sourceEvent.sourceId,
          version: sourceEvent.version,
          hash: sourceEvent.sourceHash,
          op: sourceEvent.op,
        })
        .from(sourceEvent)
        .where(
          and(
            inChain(sourceEvent, chain),
            eq(sourceEvent.origin, "pipeline"),
            inArray(sourceEvent.sourceId, wanted),
          ),
        )
        .orderBy(
          sourceEvent.sourceName,
          sourceEvent.sourceId,
          desc(sourceEvent.observedAt),
          desc(sourceEvent.id),
        );
      for (const r of rows) {
        last.set(`${r.sourceName}\0${r.sourceId}`, {
          version: r.op === "delete" ? null : r.version,
          hash: r.op === "delete" ? null : r.hash,
          deleted: r.op === "delete",
        });
      }
    },
  );
  const out: SourceEventDraft[] = [];
  const ordered = [...drafts].sort(byObservedAt);
  for (const d of ordered) {
    const key = `${d.sourceName}\0${d.sourceId}`;
    const prev = last.get(key);
    if (d.op === "delete") {
      // A deletion is an event unless the source is already deleted.
      if (
        prev !== undefined &&
        prev.version === null &&
        prev.hash === null &&
        prev.deleted
      )
        continue;
      last.set(key, { version: null, hash: null, deleted: true });
      out.push(d);
      continue;
    }
    const same =
      prev !== undefined &&
      !prev.deleted &&
      prev.version === (d.version ?? null) &&
      prev.hash === (d.sourceHash ?? null);
    if (same) continue;
    last.set(key, {
      version: d.version ?? null,
      hash: d.sourceHash ?? null,
      deleted: false,
    });
    out.push({ ...d, op: prev === undefined ? "insert" : "update" });
  }
  return out;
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

/**
 * Writes the entities of one batch. `traceIds` are all the traces rebuilt in it, also those that
 * now yield nothing (their stale rows are removed); `trace` is their merged output, `usage` the
 * usage drafts of their spans (a usage span may refer to the turn of another trace) and `aggregate`
 * the drafts of the new spans only.
 */
export async function writeEntities(
  tx: TenantTx,
  chain: LedgerContext,
  traceIds: readonly string[],
  trace: TraceEntities,
  aggregate: AggregateEntities,
  usage: readonly UsageDraft[],
  unevaluated: readonly UnevaluatedDraft[],
): Promise<void> {
  const agents = aggregateAgents(aggregate.agents);
  const principals = aggregatePrincipals(aggregate.principals);
  const conversations = aggregateConversations(aggregate.conversations);

  const signals = aggregateSignals(aggregate.signals);

  // Conversations the touched turns belong to now; their numbering changes if a turn moves or
  // disappears. Conversations are never deleted here: they exist because the ledger mentions
  // them, whatever happens to their turns (only `resetNormalization` removes them).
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
  const staleItems = itemRows
    .filter((r) => !wantedItems.has(`${r.toolCallId}/${r.rank}`))
    .map((r) => r.id);
  const staleTools = toolRows
    .filter((r) => !wantedTools.has(r.id))
    .map((r) => r.id);
  const staleTurns = turnRows
    .filter((r) => !keptTurns.has(r.id))
    .map((r) => r.id);
  await clearUsageRefs(tx, chain, {
    turns: staleTurns,
    tools: staleTools,
    items: staleItems,
  });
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

  // Usage rows: written for the spans of the touched traces, then pointed at the turns and items
  // of every trace that was rebuilt or that a written row refers to.
  const usageRows = dedupUsage(usage);
  await upsertUsage(tx, chain, usageRows);
  await deleteStaleUsage(tx, chain, traceIds, usage);
  await resolveUsage(tx, chain, [
    ...new Set([...traceIds, ...usageRows.map((d) => d.turnTraceId)]),
  ]);
  await upsertUnevaluated(tx, chain, dedupUnevaluated(unevaluated));
  await deleteStaleUnevaluated(tx, chain, traceIds, unevaluated);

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
