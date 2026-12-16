import {
  listActionCalls,
  listActionUsers,
  listToolStats,
  listToolTargets,
} from "../../analytics/actions.repo";
import {
  conversationFacts,
  conversationIssueCounts,
  listConversations,
} from "../../analytics/conversations.repo";
import {
  conversationOmissionKinds,
  countsByKind,
  listOmissions,
  omissionCountsOf,
  omissionSummary,
} from "../../analytics/omissions.repo";
import {
  pipelineFacets,
  readRun,
  readRunGraph,
  readRunItemPath,
  readRunItems,
  readRuns,
} from "../../analytics/pipelines.repo";
import { resolveConversationRef } from "../../analytics/refs.repo";
import {
  readTurnNeighbours,
  readTurnText,
} from "../../analytics/turn-context.repo";
import { toTurnSummary } from "../../analytics/turns.repo";
import { readTurnDetail } from "../../analytics/turns.service";
import { readTraceOf } from "../../trace/trace.service";
import { detail, listTraces } from "../../trace/trace.repo";
import { os } from "../base";
import { inEnvironment, inSlice, readEnvironment } from "../environment-read";
import { viaTraceRead, viaTracePage } from "../trace-read";
import { permission } from "../middleware";

export const envActivityRouter = {
  actions: {
    calls: os.envActivity.actions.calls
      .use(permission(readEnvironment))
      .handler(({ input, context }) => {
        const { environmentId, ...query } = input;
        return inSlice(context.tenant, environmentId, query, listActionCalls);
      }),
    tools: os.envActivity.actions.tools
      .use(permission(readEnvironment))
      .handler(({ input, context }) => {
        const { environmentId, ...query } = input;
        return inSlice(context.tenant, environmentId, query, listToolStats);
      }),
    toolTargets: os.envActivity.actions.toolTargets
      .use(permission(readEnvironment))
      .handler(({ input, context }) => {
        const { environmentId, ...query } = input;
        return inSlice(context.tenant, environmentId, query, listToolTargets);
      }),
    users: os.envActivity.actions.users
      .use(permission(readEnvironment))
      .handler(({ input, context }) => {
        const { environmentId, ...query } = input;
        return inSlice(context.tenant, environmentId, query, listActionUsers);
      }),
  },
  conversations: {
    list: os.envActivity.conversations.list
      .use(permission(readEnvironment))
      .handler(({ input, context }) => {
        const { environmentId, ...query } = input;
        return inSlice(context.tenant, environmentId, query, listConversations);
      }),
    issueCounts: os.envActivity.conversations.issueCounts
      .use(permission(readEnvironment))
      .handler(({ input, context }) => {
        const { environmentId, ...query } = input;
        return inSlice(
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
      .handler(({ input, context }) => {
        const { environmentId, ...query } = input;
        return inSlice(context.tenant, environmentId, query, readRuns);
      }),
    facets: os.envActivity.pipelines.facets
      .use(permission(readEnvironment))
      .handler(({ input, context }) =>
        inEnvironment(context.tenant, input.environmentId, pipelineFacets),
      ),
    get: os.envActivity.pipelines.get
      .use(permission(readEnvironment))
      .handler(async ({ input, context, errors }) => {
        const run = await inEnvironment(
          context.tenant,
          input.environmentId,
          (tx, chain) => readRun(tx, chain, input.runRef),
        );
        if (run === null) throw errors.NOT_FOUND({ message: "Run not found" });
        return run;
      }),
    graph: os.envActivity.pipelines.graph
      .use(permission(readEnvironment))
      .handler(async ({ input, context, errors }) => {
        const graph = await inEnvironment(
          context.tenant,
          input.environmentId,
          (tx, chain) => readRunGraph(tx, chain, input.runRef),
        );
        if (graph === null) {
          throw errors.NOT_FOUND({ message: "Run not found" });
        }
        return graph;
      }),
    items: os.envActivity.pipelines.items
      .use(permission(readEnvironment))
      .handler(async ({ input, context, errors }) => {
        const { environmentId, runRef, ...query } = input;
        const page = await inEnvironment(
          context.tenant,
          environmentId,
          (tx, chain) => readRunItems(tx, chain, runRef, query),
        );
        if (page === null) {
          throw errors.NOT_FOUND({ message: "Run not found" });
        }
        return page;
      }),
    itemPath: os.envActivity.pipelines.itemPath
      .use(permission(readEnvironment))
      .handler(({ input, context }) => {
        const { environmentId, runRef, ...query } = input;
        return inEnvironment(context.tenant, environmentId, (tx, chain) =>
          readRunItemPath(tx, chain, runRef, query),
        );
      }),
  },
  traces: {
    list: os.envActivity.traces.list
      .use(permission(readEnvironment))
      .handler(async ({ input, context, errors }) => {
        const { environmentId, ...query } = input;
        return viaTracePage(
          errors,
          context.tenant,
          environmentId,
          query,
          "trace",
          listTraces,
        );
      }),
    get: os.envActivity.traces.get
      .use(permission(readEnvironment))
      .handler(async ({ input, context, errors }) => {
        const { environmentId, traceRef, span } = input;
        return viaTraceRead(errors, () =>
          readTraceOf(
            context.tenant,
            environmentId,
            () => undefined,
            (tx, chain) => detail(tx, chain, traceRef, span),
          ),
        );
      }),
  },
  turns: {
    /** One turn with its tool calls and the retrieved items they returned. */
    get: os.envActivity.turns.get
      .use(permission(readEnvironment))
      .handler(async ({ input, context, errors }) => {
        const turn = await readTurnDetail(
          context.tenant,
          input.environmentId,
          input.turnRef,
        );
        if (turn === null)
          throw errors.NOT_FOUND({ message: "Turn not found" });
        return turn;
      }),
    neighbours: os.envActivity.turns.neighbours
      .use(permission(readEnvironment))
      .handler(async ({ input, context, errors }) => {
        const found = await inEnvironment(
          context.tenant,
          input.environmentId,
          (tx, chain) =>
            readTurnNeighbours(tx, chain, input.turnRef, input.radius),
        );
        if (found === null)
          throw errors.NOT_FOUND({ message: "Turn not found" });
        return found;
      }),
    text: os.envActivity.turns.text
      .use(permission(readEnvironment))
      .handler(async ({ input, context, errors }) => {
        const text = await inEnvironment(
          context.tenant,
          input.environmentId,
          (tx, chain) => readTurnText(tx, chain, input.turnRef),
        );
        if (text === null)
          throw errors.NOT_FOUND({ message: "Turn not found" });
        return text;
      }),
  },
  omissions: {
    list: os.envActivity.omissions.list
      .use(permission(readEnvironment))
      .handler(({ input, context }) => {
        const { environmentId, ...query } = input;
        return inSlice(context.tenant, environmentId, query, listOmissions);
      }),
    summary: os.envActivity.omissions.summary
      .use(permission(readEnvironment))
      .handler(({ input, context }) => {
        const { environmentId, ...query } = input;
        return inSlice(context.tenant, environmentId, query, omissionSummary);
      }),
  },
};
