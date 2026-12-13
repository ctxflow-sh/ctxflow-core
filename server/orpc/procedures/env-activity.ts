import type { Permissions } from "#shared/access";
import type { MetricsQuery } from "#shared/metrics";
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
import {
  listActionCalls,
  listActionUsers,
  listToolStats,
  listToolTargets,
} from "../../analytics/actions";
import {
  conversationFacts,
  conversationIssueCounts,
  listConversations,
} from "../../analytics/conversations";
import {
  chunkKey,
  chunkOrdinals,
  sourceTitles,
  sourceVersions,
  type SourceEventKind,
  type SourceVersions,
  versionFactsOf,
} from "../../analytics/display-facts";
import {
  evaluateItems,
  toItemLineage,
  type LineageItem,
} from "../../analytics/lineage";
import {
  conversationOmissionKinds,
  countsByKind,
  listOmissions,
  omissionCountsOf,
  omissionSummary,
  turnOmissions,
} from "../../analytics/omissions";
import {
  pipelineFacets,
  readRun,
  readRuns,
  stepContextOf,
} from "../../analytics/pipelines";
import { resolveConversationRef } from "../../analytics/refs";
import {
  conversationContext,
  turnNeighbours,
} from "../../analytics/turn-context";
import { readTurnCalls } from "../../analytics/turn-operations";
import {
  agentRefOfTurn,
  loadItems,
  loadTurn,
  parseMicros,
  toTurnSummary,
  type TurnView,
} from "../../analytics/turns";
import type { LedgerContext } from "../../ledger";
import { turnText } from "../../text/read";
import { isStatementTimeout, readTraceAs } from "../../trace";
import { detail, listTraces, prepareTraceQuery } from "../../trace/read";
import { spanLinkOf } from "../../trace/refs";
import type { TenantContext } from "../../utils/require-permission";
import { readSliceIn } from "../../utils/environment-slice";
import type { TenantTx } from "../../utils/tenant";
import { os } from "../base";
import { viaH3 } from "../h3-bridge";
import type { BridgeErrors } from "../h3-bridge";
import { permission } from "../middleware";

/** The permission of every read of this domain. */
const readEnvironment: Permissions = { environment: ["read"] };

/**
 * Runs `read` over the environment as the caller, in one read-only snapshot. An unknown
 * environment is a 404 (`withEnvironment`), as it was for the h3 routes.
 */
function inEnvironment<T>(
  errors: BridgeErrors,
  tenant: TenantContext,
  environmentId: string,
  read: (tx: TenantTx, chain: LedgerContext) => Promise<T>,
): Promise<T> {
  return viaH3(errors, () =>
    withEnvironment(tenant, environmentId, read, { snapshot: true }),
  );
}

/**
 * Runs a read of an environment slice (`from`, `to`, `agent` and the rest of `query`) as the
 * caller: one read-only snapshot, and a 404 for an agent with no turn span in the window. `read`
 * also gets the caller's context (role). Another tenant's environment is a 404 as well.
 */
function inSlice<Q extends MetricsQuery, T>(
  errors: BridgeErrors,
  tenant: TenantContext,
  environmentId: string,
  query: Q,
  read: (
    tx: TenantTx,
    chain: LedgerContext,
    query: Q,
    ctx: TenantContext,
  ) => Promise<T>,
): Promise<T> {
  return inEnvironment(errors, tenant, environmentId, (tx, chain) =>
    readSliceIn(tx, chain, query, tenant, read),
  );
}

/** The turn a route names, loaded in a snapshot; null when the environment has no such turn. */
function inTurn<T>(
  errors: BridgeErrors,
  tenant: TenantContext,
  environmentId: string,
  turnRef: string,
  read: (tx: TenantTx, chain: LedgerContext, view: TurnView) => Promise<T>,
): Promise<T | null> {
  return inEnvironment(errors, tenant, environmentId, async (tx, chain) => {
    const view = await loadTurn(tx, chain, turnRef);
    return view === null ? null : read(tx, chain, view);
  });
}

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

export const envActivityRouter = {
  actions: {
    calls: os.envActivity.actions.calls
      .use(permission(readEnvironment))
      .handler(({ input, context, errors }) => {
        const { environmentId, ...query } = input;
        return inSlice(
          errors,
          context.tenant,
          environmentId,
          query,
          listActionCalls,
        );
      }),
    tools: os.envActivity.actions.tools
      .use(permission(readEnvironment))
      .handler(({ input, context, errors }) => {
        const { environmentId, ...query } = input;
        return inSlice(
          errors,
          context.tenant,
          environmentId,
          query,
          listToolStats,
        );
      }),
    toolTargets: os.envActivity.actions.toolTargets
      .use(permission(readEnvironment))
      .handler(({ input, context, errors }) => {
        const { environmentId, ...query } = input;
        return inSlice(
          errors,
          context.tenant,
          environmentId,
          query,
          listToolTargets,
        );
      }),
    users: os.envActivity.actions.users
      .use(permission(readEnvironment))
      .handler(({ input, context, errors }) => {
        const { environmentId, ...query } = input;
        return inSlice(
          errors,
          context.tenant,
          environmentId,
          query,
          listActionUsers,
        );
      }),
  },
  conversations: {
    list: os.envActivity.conversations.list
      .use(permission(readEnvironment))
      .handler(({ input, context, errors }) => {
        const { environmentId, ...query } = input;
        return inSlice(
          errors,
          context.tenant,
          environmentId,
          query,
          listConversations,
        );
      }),
    issueCounts: os.envActivity.conversations.issueCounts
      .use(permission(readEnvironment))
      .handler(({ input, context, errors }) => {
        const { environmentId, ...query } = input;
        return inSlice(
          errors,
          context.tenant,
          environmentId,
          query,
          conversationIssueCounts,
        );
      }),
    /** Turns of a conversation in time order. The cursor is the ref of the last turn of the previous page. */
    turns: os.envActivity.conversations.turns
      .use(permission(readEnvironment))
      .handler(async ({ input, context, errors }) => {
        const { environmentId, conversationRef, limit, cursor } = input;
        const found = await inEnvironment(
          errors,
          context.tenant,
          environmentId,
          async (tx, chain) => {
            const key = await resolveConversationRef(
              tx,
              chain,
              conversationRef,
            );
            if (key === null) return null;
            const { available } = await conversationOmissionKinds(tx, chain);
            const facts = (
              await conversationFacts(tx, chain, [key], available)
            ).get(key);
            if (facts === undefined || facts.turns.length === 0) return null;
            return { facts, available: new Set(available) };
          },
        );
        if (found === null) {
          throw errors.NOT_FOUND({ message: "Conversation not found" });
        }
        const { facts, available } = found;
        const start =
          cursor === undefined
            ? 0
            : facts.turns.findIndex((t) => t.ref === cursor) + 1;
        if (cursor !== undefined && start === 0) {
          throw errors.VALIDATION({
            message: "Invalid cursor",
            data: { issues: [{ path: ["cursor"], message: "Invalid cursor" }] },
          });
        }
        const page = facts.turns.slice(start, start + limit);
        const last = page.at(-1);
        return {
          items: page.map((t, n) =>
            toTurnSummary(
              t,
              start + n + 1,
              omissionCountsOf(
                available,
                countsByKind(facts.omissions.get(t.ref) ?? []),
              ),
            ),
          ),
          nextCursor:
            last !== undefined && start + limit < facts.turns.length
              ? last.ref
              : null,
        };
      }),
  },
  pipelines: {
    list: os.envActivity.pipelines.list
      .use(permission(readEnvironment))
      .handler(({ input, context, errors }) => {
        const { environmentId, ...query } = input;
        return inSlice(errors, context.tenant, environmentId, query, readRuns);
      }),
    facets: os.envActivity.pipelines.facets
      .use(permission(readEnvironment))
      .handler(({ input, context, errors }) =>
        inEnvironment(
          errors,
          context.tenant,
          input.environmentId,
          pipelineFacets,
        ),
      ),
    get: os.envActivity.pipelines.get
      .use(permission(readEnvironment))
      .handler(async ({ input, context, errors }) => {
        const run = await inEnvironment(
          errors,
          context.tenant,
          input.environmentId,
          (tx, chain) => readRun(tx, chain, input.runRef),
        );
        if (run === null) throw errors.NOT_FOUND({ message: "Run not found" });
        return run;
      }),
  },
  traces: {
    list: os.envActivity.traces.list
      .use(permission(readEnvironment))
      .handler(async ({ input, context, errors }) => {
        const { environmentId, ...query } = input;
        try {
          return await viaH3(errors, () =>
            readTraceAs(
              context.tenant,
              environmentId,
              async (tx, chain) => ({
                prepared: await prepareTraceQuery(tx, chain, query, "trace"),
              }),
              async (tx, chain, indexing, { prepared }) => ({
                ...(await listTraces(tx, chain, query, prepared)),
                indexing,
              }),
            ),
          );
        } catch (error) {
          if (isStatementTimeout(error))
            throw errors.UNAVAILABLE({
              message: "Trace query timed out; narrow the filters",
            });
          throw error;
        }
      }),
    get: os.envActivity.traces.get
      .use(permission(readEnvironment))
      .handler(async ({ input, context, errors }) => {
        const { environmentId, traceRef, span } = input;
        try {
          return await viaH3(errors, () =>
            readTraceAs(
              context.tenant,
              environmentId,
              () => undefined,
              (tx, chain) => detail(tx, chain, traceRef, span),
            ),
          );
        } catch (error) {
          if (isStatementTimeout(error))
            throw errors.UNAVAILABLE({
              message: "Trace query timed out; narrow the filters",
            });
          throw error;
        }
      }),
  },
  turns: {
    /** One turn with its tool calls and the retrieved items they returned. */
    get: os.envActivity.turns.get
      .use(permission(readEnvironment))
      .handler(async ({ input, context, errors }) => {
        const found = await inTurn(
          errors,
          context.tenant,
          input.environmentId,
          input.turnRef,
          async (tx, chain, view) => {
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
            const [items, { omissions, unavailable }, context] =
              await Promise.all([
                loadItems(tx, calls, MAX_ITEMS_PER_CALL + 1),
                turnOmissions(tx, chain, view),
                conversationContext(tx, chain, view),
              ]);
            const kept = new Map(
              [...items].map(([id, rows]) => [
                id,
                rows.slice(0, MAX_ITEMS_PER_CALL),
              ]),
            );
            const flat = calls.flatMap((c) =>
              (kept.get(c.spanId) ?? []).map((row) => ({ call: c, row })),
            );
            const sourceOf = (row: {
              declared: Record<string, string> | null;
            }) => declaredOf(row.declared, DECLARED_SOURCE_ID);
            // Titles and version series cover records too; only the chunk numbers are chunk-only. A record
            // reads the series of `record` events and a document the one of `document` events.
            const idsOf = (record: boolean) =>
              flat.flatMap(({ row }) => {
                const id = sourceOf(row);
                return id !== null && (row.kind === "record") === record
                  ? [id]
                  : [];
              });
            const versions: VersionsByKind = {
              document: await sourceVersions(
                tx,
                chain,
                idsOf(false),
                "document",
              ),
              record: await sourceVersions(tx, chain, idsOf(true), "record"),
            };
            const callStart = (c: (typeof calls)[number]) =>
              parseMicros(c.startedAt);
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
          },
        );
        if (found === null)
          throw errors.NOT_FOUND({ message: "Turn not found" });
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
            sourceTitle:
              sourceId === null ? null : (titles.get(sourceId) ?? null),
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
        const turn: TurnDetail = {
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
        return turn;
      }),
    neighbours: os.envActivity.turns.neighbours
      .use(permission(readEnvironment))
      .handler(async ({ input, context, errors }) => {
        const found = await inEnvironment(
          errors,
          context.tenant,
          input.environmentId,
          async (tx, chain) => {
            const open = await loadTurn(tx, chain, input.turnRef);
            return open === null
              ? null
              : turnNeighbours(tx, chain, open, input.radius);
          },
        );
        if (found === null)
          throw errors.NOT_FOUND({ message: "Turn not found" });
        return found;
      }),
    text: os.envActivity.turns.text
      .use(permission(readEnvironment))
      .handler(async ({ input, context, errors }) => {
        const text = await inTurn(
          errors,
          context.tenant,
          input.environmentId,
          input.turnRef,
          (tx, chain, view) => turnText(tx, chain, view),
        );
        if (text === null)
          throw errors.NOT_FOUND({ message: "Turn not found" });
        return text;
      }),
  },
  omissions: {
    list: os.envActivity.omissions.list
      .use(permission(readEnvironment))
      .handler(({ input, context, errors }) => {
        const { environmentId, ...query } = input;
        return inSlice(
          errors,
          context.tenant,
          environmentId,
          query,
          listOmissions,
        );
      }),
    summary: os.envActivity.omissions.summary
      .use(permission(readEnvironment))
      .handler(({ input, context, errors }) => {
        const { environmentId, ...query } = input;
        return inSlice(
          errors,
          context.tenant,
          environmentId,
          query,
          omissionSummary,
        );
      }),
  },
};
