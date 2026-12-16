/**
 * Contract of the environment activity reads: what happened in an environment, read from the span
 * ledger. Tool calls and the users behind them, conversations and their turns, pipeline runs,
 * the trace explorer, one turn in detail (with its text), and omissions. Every read is scoped to
 * the active organization and needs `environment:read`.
 */
import { z } from "zod";
import {
  actionCallPageSchema,
  actionCallsQuerySchema,
  actionUsersPageSchema,
  actionUsersQuerySchema,
  toolStatsPageSchema,
  toolStatsQuerySchema,
  toolTargetsPageSchema,
  toolTargetsQuerySchema,
} from "../actions";
import {
  conversationFiltersSchema,
  conversationPageSchema,
  conversationParamsSchema,
  conversationsQuerySchema,
  issueCountsSchema,
  neighboursQuerySchema,
  pageQuerySchema,
  turnDetailSchema,
  turnParamsSchema,
  turnSummarySchema,
} from "../agent-read";
import { metricsQuerySchema } from "../metrics";
import {
  omissionPageSchema,
  omissionSummarySchema,
  omissionsQuerySchema,
} from "../omissions";
import {
  pipelineFacetsSchema,
  pipelineGroupPageSchema,
  pipelineRunDetailSchema,
  pipelineRunPageSchema,
  pipelinesQuerySchema,
  pipelineRunGraphSchema,
  runItemPathQuerySchema,
  runItemPathSchema,
  runItemsPageSchema,
  runItemsQuerySchema,
  runParamsSchema,
} from "../pipelines";
import {
  traceDetailQuerySchema,
  traceDetailSchema,
  tracePageSchema,
  traceRefParamsSchema,
  tracesQuerySchema,
} from "../trace-read";
import { turnTextSchema } from "../turn-text";
import { environmentParams, pageOutput, route } from "./conventions";
import { errors, keyErrors } from "./errors";

/** What every read of an environment can answer besides its data: the tenant checks, an unknown environment (or agent, turn, run) and a bad query. */
const readErrors = {
  ...keyErrors,
  NOT_FOUND: errors.NOT_FOUND,
  VALIDATION: errors.VALIDATION,
} as const;

/** The trace explorer reads also answer 503 when the query ran past its time limit, and 400 `sort_window_too_long` for a slow sort over a long window. */
const traceErrors = {
  ...readErrors,
  UNAVAILABLE: errors.UNAVAILABLE,
  SORT_WINDOW_TOO_LONG: errors.SORT_WINDOW_TOO_LONG,
} as const;

const BASE = "/environments/{environmentId}";

export const envActivityContract = {
  actions: {
    calls: route({
      method: "GET",
      path: `${BASE}/actions/calls`,
      operationId: "listActionCalls",
      tags: ["Actions"],
      summary: "Tool calls of an environment",
      description:
        "Newest first (keyset on event time, call id), with status, remote/local, conversation and turn. `user` keeps one user, `unattributed=true` the calls with no user; plus `from`, `to` and `agent` as the other reads.",
    })
      .meta({
        status: "done",
        audience: "public",
        scope: "project",
        mcp: { expose: true },
      })
      .input(environmentParams.and(actionCallsQuerySchema))
      .output(actionCallPageSchema)
      .errors(readErrors),
    tools: route({
      method: "GET",
      path: `${BASE}/actions/tools`,
      operationId: "listToolStats",
      tags: ["Actions"],
      summary: "Calls per tool in a window",
      description:
        "`from` and `to` are required (at most 30 days): calls with reads, writes and `unknown`, failures, median and p95 duration, and the endpoints and tables the operations of the tool reached. `agent` keeps one agent.",
    })
      .meta({
        status: "done",
        audience: "public",
        scope: "project",
        mcp: { expose: true },
      })
      .input(environmentParams.and(toolStatsQuerySchema))
      .output(toolStatsPageSchema)
      .errors(readErrors),
    toolTargets: route({
      method: "GET",
      path: `${BASE}/actions/tools/targets`,
      operationId: "listToolTargets",
      tags: ["Actions"],
      summary: "Destinations of one tool in a window",
      description:
        "Endpoints, tables and MCP resources, most calls first, a page at a time from `offset`. `from` and `to` are required (at most 30 days). The per-tool view embeds the first ones; this reads the rest.",
    })
      .meta({
        status: "done",
        audience: "public",
        scope: "project",
        mcp: { expose: false },
      })
      .input(environmentParams.and(toolTargetsQuerySchema))
      .output(toolTargetsPageSchema)
      .errors(readErrors),
    users: route({
      method: "GET",
      path: `${BASE}/actions/users`,
      operationId: "listActionUsers",
      tags: ["Actions"],
      summary: "Tool calls per end user",
      description:
        "Calls, failures and remote/local per user (identity `user.id`), most calls first (keyset), plus the explicit unattributed bucket. Filtered by `from` (inclusive), `to` (exclusive) and `agent`. The user is not verified.",
    })
      .meta({
        status: "done",
        audience: "public",
        scope: "project",
        mcp: { expose: false },
      })
      .input(environmentParams.and(actionUsersQuerySchema))
      .output(actionUsersPageSchema)
      .errors(readErrors),
  },
  conversations: {
    list: route({
      method: "GET",
      path: `${BASE}/conversations`,
      operationId: "listConversations",
      tags: ["Conversations"],
      summary: "Conversations of an environment",
      description:
        "Newest first (keyset on first_seen, id), filtered by `agent`, `user` (the user id as received), `document`, `kind` and `from` (inclusive) / `to` (exclusive). `dateMode` picks whether the range bounds first_seen (`started`, default) or overlaps the activity (`active`).",
    })
      .meta({
        status: "done",
        audience: "public",
        scope: "project",
        mcp: { expose: true },
      })
      .input(environmentParams.and(conversationsQuerySchema))
      .output(conversationPageSchema)
      .errors(readErrors),
    issueCounts: route({
      method: "GET",
      path: `${BASE}/conversations/issue-counts`,
      operationId: "getConversationIssueCounts",
      tags: ["Conversations"],
      summary: "Omission counts of the conversations a filter matches",
      description:
        "How many of the conversations that match the list filters (`agent`, `user`, `document`, `from`, `to`, `dateMode`; no page, no `kind`) have at least one omission of each kind, and how many match in all. A kind the environment cannot compute is null, never 0.",
    })
      .meta({
        status: "done",
        audience: "public",
        scope: "project",
        mcp: { expose: false },
      })
      .input(environmentParams.and(conversationFiltersSchema))
      .output(issueCountsSchema)
      .errors(readErrors),
    turns: route({
      method: "GET",
      path: `${BASE}/conversations/{conversationRef}/turns`,
      operationId: "listConversationTurns",
      tags: ["Conversations"],
      summary: "Turns of a conversation",
      description:
        "In time order. The cursor is the ref of the last turn of the previous page.",
    })
      .meta({
        status: "done",
        audience: "public",
        scope: "project",
        mcp: { expose: true },
      })
      .input(conversationParamsSchema.and(pageQuerySchema))
      .output(pageOutput(turnSummarySchema))
      .errors(readErrors),
  },
  pipelines: {
    list: route({
      method: "GET",
      path: `${BASE}/pipelines`,
      operationId: "listPipelineRuns",
      tags: ["Pipelines"],
      summary: "Pipeline runs of an environment",
      description:
        "Newest first (keyset on start time and ref): the runs the application declared and the steps of a trace with none. `from` and `to` bound the start of the run; `status`, `q`, `name`, `worker`, `step` and the artifact filter narrow it. With `groupBy` it returns the groups, and with a `group` as well the runs of that group. `instrumented` is false when the environment has no step at all.",
    })
      .meta({
        status: "done",
        audience: "public",
        scope: "project",
        mcp: { expose: true },
      })
      .input(environmentParams.and(pipelinesQuerySchema))
      .output(z.union([pipelineRunPageSchema, pipelineGroupPageSchema]))
      .errors(readErrors),
    facets: route({
      method: "GET",
      path: `${BASE}/pipelines/facets`,
      operationId: "getPipelineFacets",
      tags: ["Pipelines"],
      summary: "Values the pipeline filters offer",
      description:
        "Pipeline names, workers, step names and artifact kinds of the environment, for the filter pickers.",
    })
      .meta({
        status: "done",
        audience: "public",
        scope: "project",
        mcp: { expose: false },
      })
      .input(environmentParams)
      .output(pipelineFacetsSchema)
      .errors(readErrors),
    get: route({
      method: "GET",
      path: `${BASE}/pipelines/{runRef}`,
      operationId: "getPipelineRun",
      tags: ["Pipelines"],
      summary: "One pipeline run with its steps",
      description:
        "The run with its child runs and its steps (names, status, counts, turns and calls).",
    })
      .meta({
        status: "done",
        audience: "public",
        scope: "project",
        mcp: { expose: true },
      })
      .input(runParamsSchema)
      .output(pipelineRunDetailSchema)
      .errors(readErrors),
    graph: route({
      method: "GET",
      path: `${BASE}/pipelines/{runRef}/graph`,
      operationId: "getPipelineRunGraph",
      tags: ["Pipelines"],
      summary: "Step graph of a pipeline run",
      description:
        "One node per step name of the run (with its parent step, executions and failures) and the edges between them: `data` where an item that one step outputs is taken as input by another, `order` between siblings with no data between them.",
    })
      .meta({
        status: "done",
        audience: "public",
        scope: "project",
        mcp: { expose: false },
      })
      .input(runParamsSchema)
      .output(pipelineRunGraphSchema)
      .errors(readErrors),
    items: route({
      method: "GET",
      path: `${BASE}/pipelines/{runRef}/items`,
      operationId: "listPipelineRunItems",
      tags: ["Pipelines"],
      summary: "Items a pipeline run generated",
      description:
        "The distinct items the steps of the run name (pages, sections, chunks, records...), by kind, ref and version (keyset), with the steps that output and take each. `kind`, `edge` (an edge id of the graph) and `step` (a node id) narrow the page; `kinds` counts the whole run.",
    })
      .meta({
        status: "done",
        audience: "public",
        scope: "project",
        mcp: { expose: false },
      })
      .input(runItemsQuerySchema)
      .output(runItemsPageSchema)
      .errors(readErrors),
    itemPath: route({
      method: "GET",
      path: `${BASE}/pipelines/{runRef}/items/path`,
      operationId: "getPipelineRunItemPath",
      tags: ["Pipelines"],
      summary: "Path of one item through the steps of a run",
      description:
        "The lineage of one item inside the run, both ways: the items it derives from and the items derived from it, with the nodes, edges and step executions on the path and where the path stops with no step that takes the item.",
    })
      .meta({
        status: "done",
        audience: "public",
        scope: "project",
        mcp: { expose: false },
      })
      .input(runItemPathQuerySchema)
      .output(runItemPathSchema)
      .errors(readErrors),
  },
  traces: {
    list: route({
      method: "GET",
      path: `${BASE}/traces`,
      operationId: "listTraces",
      tags: ["Traces"],
      summary: "Traces of an environment",
      description:
        "Keyset page of traces over a received-time window, with the state of the span index. Sorts other than `newest` and `oldest` need a window of at most one day.",
    })
      .meta({
        status: "done",
        audience: "public",
        scope: "project",
        mcp: { expose: true },
      })
      .input(environmentParams.and(tracesQuerySchema))
      .output(tracePageSchema)
      .errors(traceErrors),
    get: route({
      method: "GET",
      path: `${BASE}/traces/{traceRef}`,
      operationId: "getTrace",
      tags: ["Traces"],
      summary: "One trace with its spans",
      description: "`span` is a span that must be among the spans returned.",
    })
      .meta({
        status: "done",
        audience: "public",
        scope: "project",
        mcp: { expose: true },
      })
      .input(traceRefParamsSchema.and(traceDetailQuerySchema))
      .output(traceDetailSchema)
      .errors(traceErrors),
  },
  turns: {
    get: route({
      method: "GET",
      path: `${BASE}/turns/{turnRef}`,
      operationId: "getTurn",
      tags: ["Turns"],
      summary: "One turn with its tool calls and retrieved items",
    })
      .meta({
        status: "done",
        audience: "public",
        scope: "project",
        mcp: { expose: true },
      })
      .input(turnParamsSchema)
      .output(turnDetailSchema)
      .errors(readErrors),
    neighbours: route({
      method: "GET",
      path: `${BASE}/turns/{turnRef}/neighbours`,
      operationId: "getTurnNeighbours",
      tags: ["Turns"],
      summary: "The turns around one turn of its conversation",
      description: "Up to `radius` turns on each side, for the turn tabs.",
    })
      .meta({
        status: "done",
        audience: "public",
        scope: "project",
        mcp: { expose: false },
      })
      .input(turnParamsSchema.and(neighboursQuerySchema))
      .output(z.array(turnSummarySchema))
      .errors(readErrors),
    text: route({
      method: "GET",
      path: `${BASE}/turns/{turnRef}/text`,
      operationId: "getTurnText",
      tags: ["Turns"],
      summary: "The text of one turn",
      description:
        "Prompt, answer, tool calls and retrieved items, each with a state, so a missing text always says why.",
    })
      .meta({
        status: "done",
        audience: "public",
        scope: "project",
        mcp: { expose: true },
      })
      .input(turnParamsSchema)
      .output(turnTextSchema)
      .errors(readErrors),
  },
  omissions: {
    list: route({
      method: "GET",
      path: `${BASE}/omissions`,
      operationId: "listOmissions",
      tags: ["Omissions"],
      summary: "Omissions of an environment",
      description:
        "Newest first (keyset on time, turn, kind, subject), filtered by `kind`, `from` (inclusive), `to` (exclusive) and `agent`. Kinds whose signals are missing are listed in `unavailable` and give no rows.",
    })
      .meta({
        status: "done",
        audience: "public",
        scope: "project",
        mcp: { expose: true },
      })
      .input(environmentParams.and(omissionsQuerySchema))
      .output(omissionPageSchema)
      .errors(readErrors),
    summary: route({
      method: "GET",
      path: `${BASE}/omissions/summary`,
      operationId: "getOmissionSummary",
      tags: ["Omissions"],
      summary: "Omissions per kind",
      description:
        "Count per kind, filtered by `from` (inclusive), `to` (exclusive) and `agent`. A kind whose signals are missing is `unavailable` with the reason, never 0.",
    })
      .meta({
        status: "done",
        audience: "public",
        scope: "project",
        mcp: { expose: true },
      })
      .input(environmentParams.and(metricsQuerySchema))
      .output(omissionSummarySchema)
      .errors(readErrors),
  },
};
