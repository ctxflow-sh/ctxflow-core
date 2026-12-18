/**
 * The detail of one turn: its tool calls and the context items they returned, with the lineage of
 * each item, the version series and titles of its source, the chunk numbers, the omissions and
 * the conversation around it. The facts are read in one read-only snapshot; the view is built
 * from them afterwards.
 */
import {
  DECLARED_SOURCE_HASH,
  DECLARED_SOURCE_ID,
  DECLARED_SOURCE_VERSION,
  MAX_ITEMS_PER_CALL,
  type ContextItemView,
  type ToolCallView,
  type TurnDetail,
} from "#shared/agent-read";
import { OMISSION_KINDS } from "#shared/omissions";
import { versionKey } from "#shared/version-key";
import type { LedgerContext } from "../ledger";
import { spanLinkOf } from "../trace/refs";
import { withEnvironment, type Tx } from "../utils/tenant";
import type { TenantContext } from "../utils/tenant-context";
import {
  chunkKey,
  chunkOrdinals,
  sourceTitles,
  sourceVersions,
  type SourceEventKind,
  type SourceVersions,
  versionFactsOf,
} from "./display-facts.repo";
import { evaluateItems, toItemLineage, type LineageItem } from "./lineage.repo";
import {
  countsByKind,
  omissionCountsOf,
  turnOmissions,
} from "./omissions.repo";
import { stepContextOf } from "./pipelines.repo";
import { conversationContext } from "./turn-context.repo";
import { readTurnCalls } from "./turn-operations.repo";
import {
  agentRefOfTurn,
  loadItems,
  loadTurn,
  parseMicros,
  toTurnSummary,
  type TurnView,
} from "./turns.repo";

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

/** Everything the snapshot read of a turn finds; `toTurnDetail` builds the view from it. */
async function readTurnFacts(tx: Tx, chain: LedgerContext, view: TurnView) {
  const activity = await readTurnCalls(
    tx,
    chain,
    view.trace,
    view.key.spanId,
    view.turn.step.value,
  );
  const calls = activity.calls.flatMap((c) => {
    const span = view.trace.byId.get(c.id);
    return span === undefined ? [] : [span];
  });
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
  const callStart = (c: (typeof calls)[number]) => parseMicros(c.startedAt);
  const subjects: LineageItem[] = flat.map(({ call, row }) => {
    const callT = callStart(call);
    const t = callT ?? parseMicros(view.turn.startedAt);
    const tOrigin = callT === null ? "turn" : "tool_call";
    return {
      kind: row.kind,
      itemRef: row.itemRef,
      verifiable: row.verifiable,
      declared: row.declared,
      t,
      tOrigin: t === null ? null : tOrigin,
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
  // The step the turn runs in, as the run page reader gives it.
  const stepSpan = view.turn.step.value;
  const step =
    stepSpan === null
      ? null
      : await stepContextOf(tx, chain, view.key.traceId, stepSpan);
  return {
    environmentId: chain.environmentId,
    view,
    step,
    activity,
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
}

type TurnFacts = Awaited<ReturnType<typeof readTurnFacts>>;

/** The turn view from the facts of its snapshot read. */
function toTurnDetail(found: TurnFacts): TurnDetail {
  const {
    view,
    step,
    activity,
    flat,
    subjects,
    evaluated,
    versions,
    titles,
    ordinals,
  } = found;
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
      declaredSource: row.declared,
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
  const toolCalls: ToolCallView[] = activity.calls.map((c) => ({
    ...c,
    contextItems: byCall.get(c.id) ?? [],
    contextItemsTruncated:
      (found.items.get(c.id)?.length ?? 0) > MAX_ITEMS_PER_CALL,
  }));
  const unavailableKinds = new Set(found.unavailable.map((u) => u.kind));
  const counts = omissionCountsOf(
    new Set(OMISSION_KINDS.filter((k) => !unavailableKinds.has(k))),
    // Low-confidence omissions are listed in `omissions` but never counted.
    countsByKind(found.omissions),
  );
  const span = spanLinkOf(
    found.environmentId,
    view.key.traceId,
    view.key.spanId,
  );
  return {
    ...toTurnSummary(view, found.context?.position ?? null, counts),
    span,
    step,
    conversationKey: view.conversationKey,
    conversation: found.context,
    agent: agentRefOfTurn(view),
    principalRef: view.turn.endUser,
    closed: view.turn.endedAt !== null,
    toolCalls,
    outsideTool: activity.outsideTool,
    protocolCalls: activity.protocolCalls,
    modelTransport: activity.modelTransport,
    omissions: found.omissions,
    unavailableOmissions: found.unavailable,
  };
}

/** One turn with its tool calls and the retrieved items they returned; null when the environment has no such turn. */
export async function readTurnDetail(
  tenant: TenantContext,
  environmentId: string,
  turnRef: string,
): Promise<TurnDetail | null> {
  const found = await withEnvironment(
    tenant,
    environmentId,
    async (tx, chain) => {
      const view = await loadTurn(tx, chain, turnRef);
      return view === null ? null : readTurnFacts(tx, chain, view);
    },
    { snapshot: true },
  );
  return found === null ? null : toTurnDetail(found);
}
