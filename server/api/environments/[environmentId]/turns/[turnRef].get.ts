import { and, asc, eq, getTableColumns, lte, sql } from "drizzle-orm";
import {
  DECLARED_SOURCE_HASH,
  DECLARED_SOURCE_ID,
  DECLARED_SOURCE_VERSION,
  MAX_ITEMS_PER_CALL,
  turnParamsSchema,
  type ContextItemView,
  type ToolCallView,
  type TurnDetail,
} from "#shared/agent-read";
import { versionKey } from "#shared/version-key";
import {
  agent,
  contextItem,
  conversation,
  principal,
  toolCall,
  turn,
} from "../../../../db/schema";
import { inChain, isToolCall } from "../../../../analytics/slice";
import { itemLineages } from "../../../../analytics/lineage";
import {
  conversationOmissionKinds,
  omissionCountsOf,
  turnOmissions,
} from "../../../../analytics/omissions";
import { OMISSION_KINDS, type OmissionKind } from "#shared/omissions";
import {
  chunkKey,
  chunkOrdinals,
  sourceTitles,
  sourceVersions,
  type SourceEventKind,
  type SourceVersions,
  versionFactsOf,
} from "../../../../analytics/display-facts";
import { conversationContext } from "../../../../analytics/turn-context";
import {
  assembleTurnCalls,
  readTurnCalls,
} from "../../../../analytics/turn-operations";
import { declaredMismatch } from "#shared/operation-access";
import { turnIdByRef } from "../../../../analytics/refs";
import { stepContextOf } from "../../../../analytics/pipelines";
import { spanLinkOf } from "../../../../trace/refs";

/** A non-empty value the span declared for `key` (C1), else null. */
function declaredOf(
  declared: Record<string, string> | null,
  key: string,
): string | null {
  const value = declared?.[key];
  return value === undefined || value === "" ? null : value;
}

type VersionsByKind = Record<SourceEventKind, Map<string, SourceVersions>>;

/** The series of the source of an item: a `record` reads the record series, any other item the document one. */
function seriesOf(
  versions: VersionsByKind,
  itemKind: ContextItemView["kind"] | undefined,
  sourceId: string | null,
): SourceVersions | undefined {
  if (sourceId === null) return undefined;
  return versions[itemKind === "record" ? "record" : "document"].get(sourceId);
}

/** One turn with its tool calls and the context items they returned. */
export default defineEventHandler(async (event): Promise<TurnDetail> => {
  const ctx = await requirePermission(event, { environment: ["read"] });
  const { environmentId, turnRef } = await getValidatedRouterParams(
    event,
    turnParamsSchema.parse,
  );
  const found = await withEnvironment(
    ctx,
    environmentId,
    async (tx, chain) => {
      const turnId = await turnIdByRef(tx, chain, turnRef);
      if (turnId === null) return null;
      // Stage 1: everything that needs only the turn id, queued together on the transaction's
      // connection (postgres.js pipelines them: one round trip for the lot). The calls, items,
      // omissions of a turn that does not exist come back empty and are dropped.
      const rowQuery = tx
        .select({
          turn,
          agentId: agent.id,
          serviceName: agent.serviceName,
          agentName: agent.name,
          principalRef: principal.userRef,
          conversationKey: conversation.conversationKey,
          conversationFirstSeen: conversation.firstSeen,
          conversationTitle: conversation.title,
        })
        .from(turn)
        .leftJoin(conversation, eq(conversation.id, turn.conversationId))
        .leftJoin(agent, eq(agent.id, turn.agentId))
        .leftJoin(principal, eq(principal.id, turn.principalId))
        .where(and(...inChain(turn, chain), eq(turn.id, turnId)));
      const callsQuery = tx
        .select({ ...getTableColumns(toolCall), tool: isToolCall })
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
      const [[row], calls, items, turnCalls, { omissions, unavailable }] =
        await Promise.all([
          rowQuery,
          callsQuery,
          itemsQuery,
          readTurnCalls(tx, chain, turnId),
          turnOmissions(tx, chain, turnId),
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
      const declared = kept.map(({ item }) => ({
        item,
        sourceId: declaredOf(item.declaredC1, DECLARED_SOURCE_ID),
      }));
      // Titles and version series cover records too (a record's declared title and version are shown,
      // D13); only the chunk numbers below are chunk-only. A record reads the series of `record`
      // events and a document the one of `document` events: the same id can be both (D21).
      // Version series of the sources of the turn, in this environment: they number the served and the newest version.
      const idsOf = (record: boolean) =>
        declared
          .filter(({ item }) => (item.kind === "record") === record)
          .flatMap(({ sourceId }) => (sourceId === null ? [] : [sourceId]));
      const versions: VersionsByKind = {
        document: await sourceVersions(tx, chain, idsOf(false), "document"),
        record: await sourceVersions(tx, chain, idsOf(true), "record"),
      };
      const titles = await sourceTitles(
        tx,
        chain,
        declared.flatMap(({ sourceId }) =>
          sourceId === null ? [] : [sourceId],
        ),
      );
      const sourceOf = new Map(
        declared.map(({ item, sourceId }) => [item.id, sourceId]),
      );
      const kindOf = new Map(declared.map(({ item }) => [item.id, item.kind]));
      const [lineage, context, ordinals, step] = await Promise.all([
        itemLineages(
          tx,
          chain,
          turnId,
          kept.map(({ item }) => item.id),
          (itemId, key) => {
            const sourceId = sourceOf.get(itemId) ?? null;
            return versionFactsOf(
              seriesOf(versions, kindOf.get(itemId), sourceId),
              key,
            );
          },
          (itemId) => (sourceOf.get(itemId) ?? null) !== null,
        ),
        row.turn.conversationId === null || row.conversationFirstSeen === null
          ? null
          : conversationContext(
              tx,
              chain,
              {
                id: row.turn.id,
                conversationId: row.turn.conversationId,
                startedAt: row.turn.startedAt,
              },
              row.conversationFirstSeen,
              row.conversationTitle,
            ),
        // Display facts: the chunk numbers and version numbers of the documents of the turn.
        chunkOrdinals(
          tx,
          chain,
          declared
            .filter(({ item }) => item.identified && item.kind === "chunk")
            .map(({ item, sourceId }) => ({
              sourceId,
              itemRef: item.itemRef,
            })),
        ),
        // The step the turn runs in (7-3); null outside any step.
        row.turn.stepSpanRef === null
          ? null
          : stepContextOf(tx, chain, row.turn.traceId, row.turn.stepSpanRef),
      ]);
      return {
        row,
        calls,
        items,
        turnCalls,
        omissions,
        unavailable,
        lineage,
        context,
        ordinals,
        step,
        versions,
        titles,
      };
    },
    { snapshot: true },
  );
  if (found === null) {
    throw createError({ statusCode: 404, statusMessage: "Turn not found" });
  }
  const {
    row,
    calls,
    items,
    turnCalls,
    omissions,
    unavailable,
    lineage,
    context,
    ordinals,
    step,
    versions,
    titles,
  } = found;
  const activity = assembleTurnCalls(
    turnCalls.operations,
    turnCalls.writes,
    calls,
    turnCalls.steps,
    {
      environmentId,
      traceId: row.turn.traceId,
      stepSpanRef: row.turn.stepSpanRef,
    },
  );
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
      throw new Error(
        `turn ${turnRef}: no lineage for context item ${item.id}`,
      );
    }
    const sourceId = declaredOf(item.declaredC1, DECLARED_SOURCE_ID);
    const source = seriesOf(versions, item.kind, sourceId);
    list.push({
      rank: item.rank,
      kind: item.kind,
      ref: item.itemRef,
      score: item.score,
      declaredC1: item.declaredC1 ?? null,
      hasContentHash: item.contentHash !== null,
      chunkOrdinal:
        item.kind === "chunk" && item.identified
          ? (ordinals.get(chunkKey(sourceId, item.itemRef)) ?? null)
          : null,
      version: versionFactsOf(
        source,
        versionKey(
          declaredOf(item.declaredC1, DECLARED_SOURCE_VERSION),
          declaredOf(item.declaredC1, DECLARED_SOURCE_HASH),
        ),
      ),
      sourceTitle: sourceId === null ? null : (titles.get(sourceId) ?? null),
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
    spanRef: c.spanRef,
    span: spanLinkOf(environmentId, row.turn.traceId, c.spanRef),
    toolName: c.toolName,
    side: c.side,
    kind: c.kind,
    tool: c.tool,
    status: c.status,
    pairId: c.pairId,
    remote: c.remote,
    startedAt: c.startedAt?.toISOString() ?? null,
    endedAt: c.endedAt?.toISOString() ?? null,
    contextItems: byCall.get(c.id) ?? [],
    contextItemsTruncated: truncated.has(c.id),
    serverName: c.serverName,
    access: c.access,
    declaredOperation: c.declaredOperation,
    declaredMismatch: declaredMismatch(c.declaredOperation, c.access),
    activity: activity.byTool.get(c.id) ?? {
      operations: [],
      writes: [],
      transport: [],
    },
  }));
  return {
    ...toTurnSummary(row.turn, counts),
    span: spanLinkOf(environmentId, row.turn.traceId, row.turn.rootSpanId),
    step,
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
    outsideTool: activity.outsideTool,
    protocolCalls: activity.protocolCalls,
    modelTransport: activity.modelTransport,
    omissions,
    unavailableOmissions: unavailable,
  };
});
