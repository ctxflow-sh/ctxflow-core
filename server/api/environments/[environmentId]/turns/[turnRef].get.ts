import {
  DECLARED_SOURCE_HASH,
  DECLARED_SOURCE_ID,
  DECLARED_SOURCE_VERSION,
  MAX_ITEMS_PER_CALL,
  turnParamsSchema,
  type ContextItemView,
  type ToolCallView,
  type TurnDetail,
  type TurnStepContext,
} from "#shared/agent-read";
import { versionKey } from "#shared/version-key";
import {
  declaredMismatch,
  parseDeclaredOperation,
} from "#shared/operation-access";
import { OMISSION_KINDS } from "#shared/omissions";
import {
  chunkKey,
  chunkOrdinals,
  sourceTitles,
  sourceVersions,
  type SourceEventKind,
  type SourceVersions,
  versionFactsOf,
} from "../../../../analytics/display-facts";
import {
  evaluateItems,
  toItemLineage,
  type LineageItem,
} from "../../../../analytics/lineage";
import {
  countsByKind,
  omissionCountsOf,
  turnOmissions,
} from "../../../../analytics/omissions";
import { conversationContext } from "../../../../analytics/turn-context";
import {
  agentRefOfTurn,
  callKindOf,
  callNameOf,
  callsOfTurn,
  callStatusOf,
  iso,
  isToolCallSpan,
  loadItems,
  loadTurn,
  parseMicros,
  toTurnSummary,
  type TurnView,
} from "../../../../analytics/turns";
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
  itemKind: string,
  sourceId: string | null,
): SourceVersions | undefined {
  if (sourceId === null) return undefined;
  return versions[itemKind === "record" ? "record" : "document"].get(sourceId);
}

/**
 * The step a turn runs in, from the step span the labels name. The run ref is the pipeline ref the
 * step span carries; the pipelines task replaces this with its own function for the run page.
 */
function stepOf(view: TurnView): TurnStepContext | null {
  const id = view.turn.step.value;
  const s = id === null ? undefined : view.trace.byId.get(id);
  if (s === undefined || s.stepName === null) return null;
  return {
    runRef: s.pipelineRef,
    runName: s.pipelineName,
    stepName: s.stepName,
    stepStatus: s.stepStatus === "ok" ? "ok" : "failed",
    attempt: s.stepAttempt,
  };
}

/** One turn with its tool calls and the retrieved items they returned. */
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
      const view = await loadTurn(tx, chain, turnRef);
      if (view === null) return null;
      const calls = callsOfTurn(view.trace, view.key.spanId);
      const [items, { omissions, unavailable }, context] = await Promise.all([
        loadItems(tx, calls, MAX_ITEMS_PER_CALL + 1),
        turnOmissions(tx, chain, view),
        conversationContext(tx, chain, view),
      ]);
      const kept = new Map(
        [...items].map(([id, rows]) => [id, rows.slice(0, MAX_ITEMS_PER_CALL)]),
      );
      const flat = calls.flatMap((c) =>
        (kept.get(c.spanId) ?? []).map((row) => ({ call: c, row })),
      );
      const sourceOf = (row: { declared: Record<string, string> | null }) =>
        declaredOf(row.declared, DECLARED_SOURCE_ID);
      // Titles and version series cover records too; only the chunk numbers are chunk-only. A record
      // reads the series of `record` events and a document the one of `document` events.
      const idsOf = (record: boolean) =>
        flat.flatMap(({ row }) => {
          const id = sourceOf(row);
          return id !== null && (row.kind === "record") === record ? [id] : [];
        });
      const versions: VersionsByKind = {
        document: await sourceVersions(tx, chain, idsOf(false), "document"),
        record: await sourceVersions(tx, chain, idsOf(true), "record"),
      };
      const callStart = (c: (typeof calls)[number]) =>
        parseMicros(c.startedAt);
      const subjects: LineageItem[] = flat.map(({ call, row }) => {
        const callT = callStart(call);
        const t = callT ?? parseMicros(view.turn.startedAt);
        return {
          kind: row.kind,
          itemRef: row.itemRef,
          verifiable: row.verifiable,
          declared: row.declared,
          t,
          tOrigin: t === null ? null : callT !== null ? "tool_call" : "turn",
        };
      });
      const [titles, ordinals, evaluated] = await Promise.all([
        sourceTitles(
          tx,
          chain,
          flat.flatMap(({ row }) => sourceOf(row) ?? []),
        ),
        chunkOrdinals(
          tx,
          chain,
          flat
            .filter(({ row }) => row.identified && row.kind === "chunk")
            .map(({ row }) => ({
              sourceId: sourceOf(row),
              itemRef: row.itemRef,
            })),
        ),
        evaluateItems(tx, chain, subjects),
      ]);
      return {
        view,
        calls,
        items,
        flat,
        subjects,
        evaluated,
        omissions,
        unavailable,
        context,
        versions,
        titles,
        ordinals,
      };
    },
    { snapshot: true },
  );
  if (found === null) {
    throw createError({ statusCode: 404, statusMessage: "Turn not found" });
  }
  const { view, calls, flat, subjects, evaluated, versions, titles, ordinals } =
    found;
  const byCall = new Map<string, ContextItemView[]>();
  flat.forEach(({ call, row }, n) => {
    const sourceId = declaredOf(row.declared, DECLARED_SOURCE_ID);
    const series = seriesOf(versions, row.kind, sourceId);
    const versionOf = (key: string | null) => versionFactsOf(series, key);
    const list = byCall.get(call.spanId) ?? [];
    list.push({
      rank: row.rank,
      kind: row.kind,
      ref: row.itemRef,
      score: row.score,
      declaredC1: row.declared,
      hasContentHash: row.contentHash !== null,
      chunkOrdinal:
        row.kind === "chunk" && row.identified
          ? (ordinals.get(chunkKey(sourceId, row.itemRef)) ?? null)
          : null,
      version: versionOf(
        versionKey(
          declaredOf(row.declared, DECLARED_SOURCE_VERSION),
          declaredOf(row.declared, DECLARED_SOURCE_HASH),
        ),
      ),
      sourceTitle: sourceId === null ? null : (titles.get(sourceId) ?? null),
      lineage: toItemLineage(
        subjects[n]!,
        evaluated[n]!,
        versionOf,
        sourceId !== null,
      ),
    });
    byCall.set(call.spanId, list);
  });
  const empty = { operations: [], writes: [], transport: [] };
  const toolCalls: ToolCallView[] = calls.map((c) => {
    const declaredOperation =
      parseDeclaredOperation(c.toolDeclaredOp ?? undefined) ?? null;
    return {
      id: c.spanId,
      spanRef: c.spanId,
      span: spanLinkOf(environmentId, view.key.traceId, c.spanId),
      toolName: callNameOf(c),
      side: c.toolSide ?? "client",
      kind: callKindOf(c),
      tool: isToolCallSpan(c),
      status: callStatusOf(c),
      pairId: c.pairId,
      remote: c.toolRemote ?? false,
      startedAt: iso(c.startedAt),
      endedAt: iso(c.endedAt),
      contextItems: byCall.get(c.spanId) ?? [],
      contextItemsTruncated:
        (found.items.get(c.spanId)?.length ?? 0) > MAX_ITEMS_PER_CALL,
      serverName: c.toolServer,
      // The observed access comes from the call's child operations, which the operations task reads.
      access: null,
      declaredOperation,
      declaredMismatch: declaredMismatch(declaredOperation, null),
      activity: empty,
    };
  });
  const unavailableKinds = new Set(found.unavailable.map((u) => u.kind));
  const counts = omissionCountsOf(
    new Set(OMISSION_KINDS.filter((k) => !unavailableKinds.has(k))),
    // Low-confidence omissions are listed in `omissions` but never counted.
    countsByKind(found.omissions),
  );
  const span = spanLinkOf(environmentId, view.key.traceId, view.key.spanId);
  return {
    ...toTurnSummary(view, found.context?.position ?? null, counts),
    span,
    step: stepOf(view),
    conversationKey: view.conversationKey,
    conversation: found.context,
    agent: agentRefOfTurn(view),
    principalRef: view.turn.endUser,
    closed: view.turn.endedAt !== null,
    toolCalls,
    outsideTool: empty,
    protocolCalls: { count: 0, methods: [], operations: [] },
    modelTransport: [],
    omissions: found.omissions,
    unavailableOmissions: found.unavailable,
  };
});
