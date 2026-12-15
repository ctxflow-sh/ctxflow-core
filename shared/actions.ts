import { z } from "zod";
import { pageQuerySchema } from "./agent-read";
import { isoDateTime, pageOutput } from "./contract/conventions";
import { agentFilterSchema, metricsQuerySchema } from "./metrics";
import {
  appliedWindowSchema,
  checkWindow,
  windowFields,
} from "./call-operations";
import { operationAccessSchema } from "./operation-access";
import { spanLinkSchema } from "./trace-read";

/**
 * Actions per end user: the tool calls of the agent (kind `tool`, not retrieval or
 * rerank) grouped by the user the turn names (`user.id`, identity C3). One action is one logical
 * call: the client and the server call of one pair count once. A call whose turn names no user is
 * in the explicit "unattributed" bucket, never dropped. No verification semantics: this is
 * who the agent says it acted for, as received.
 */

/** Query of `GET /api/environments/:environmentId/actions/users`: `from` inclusive, `to` exclusive. */
export const actionUsersQuerySchema = metricsQuerySchema.and(pageQuerySchema);
export type ActionUsersQuery = z.infer<typeof actionUsersQuerySchema>;

/**
 * Query of `GET /api/environments/:environmentId/actions/calls`: the calls of the slice, newest
 * first. `user` (the user id as received) keeps one user; `unattributed=true` keeps the calls with
 * no user; both together are invalid; neither lists all calls.
 */
export const actionCallsQuerySchema = metricsQuerySchema.and(
  pageQuerySchema
    .extend({
      user: z.string().min(1).max(256).optional(),
      unattributed: z
        .boolean()
        .or(z.stringbool())
        .describe(
          "Keep only the calls with no user. Accepts true/false, 1/0, yes/no, on/off.",
        )
        .optional(),
    })
    .refine((q) => !(q.user !== undefined && q.unattributed === true), {
      message: "`user` and `unattributed` are exclusive",
      path: ["user"],
    }),
);
export type ActionCallsQuery = z.infer<typeof actionCallsQuerySchema>;

/** Calls of a user (or of the unattributed bucket) in the slice. */
const actionTotalsSchema = z.object({
  /** Logical calls (a client/server pair counts once). */
  calls: z.number(),
  /**
   * Calls with status `error` on either side, among tool calls only (a native retrieval tool is
   * one): a failed generic retrieval or rerank is a `retrieval_failed` omission, not a failure here.
   */
  failures: z.number(),
  /**
   * Calls that cross a process boundary: span kind CLIENT, MCP or RPC, or reported by the server
   * side (a server span is by definition not in-process, even without its client twin).
   */
  remoteCalls: z.number(),
  /** `calls - remoteCalls`: in-process calls. */
  localCalls: z.number(),
  /** ISO 8601, event time of the latest turn with a call; null when there are none. */
  lastCallAt: isoDateTime.nullable(),
});
export type ActionTotals = z.infer<typeof actionTotalsSchema>;

const userActionsSchema = actionTotalsSchema.extend({
  /** The user id as received (`user.id`); pass it as `user` to list the calls. */
  userRef: z.string(),
});

/**
 * Both endpoints say `unavailable` (reason with the integration that unlocks it, never a 0) when
 * tool calls are missing; the per-user views (`/users`, `/calls?user=` and
 * `/calls?unattributed=true`) also need identity, like metric M4.
 */

/** Calls and failures of one tool in the slice. */
const toolActionsSchema = z.object({
  toolName: z.string(),
  calls: z.number(),
  failures: z.number(),
});

/** Whole-slice figures above the per-user list: they do not depend on the page. */
const actionsSummarySchema = z.object({
  /** All logical calls of the slice, attributed or not. */
  totals: actionTotalsSchema,
  /** Distinct end users with at least one call. */
  users: z.number(),
  /** The tools with most calls, at most 10, most first. */
  byTool: z.array(toolActionsSchema),
});
export type ActionsSummary = z.infer<typeof actionsSummarySchema>;

/** Response of `GET .../actions/users`: users by calls, most first. */
export const actionUsersPageSchema = pageOutput(userActionsSchema).extend({
  /**
   * Whole-slice summary (it does not depend on the page). Only the first page (no `cursor`) has
   * it: pages after it, and an unavailable environment, have `null`.
   */
  summary: actionsSummarySchema.nullable(),
  /** Calls whose turn names no user; present on every page. Null when unavailable. */
  unattributed: actionTotalsSchema.nullable(),
  /** Why the actions cannot be computed (tool calls not received); then no figure is a 0. */
  unavailable: z.string().nullable(),
});
export type ActionUsersPage = z.infer<typeof actionUsersPageSchema>;

export type ActionSide = "client" | "server";

/** One logical tool call. */
const actionCallSchema = z.object({
  /**
   * The hashed span ref (`span.span_ref`) of the call's head row (the client row of a pair): stable,
   * and the keyset tie-break. It is also the value of `?call=` on the turn page, and it equals
   * `span.spanRef` and the `spanRef` of the matching `TurnToolCall`.
   */
  id: z.string(),
  /** The head row of the call, for the trace explorer (`spanRef` is the hashed ref, as `id`). */
  span: spanLinkSchema,
  toolName: z.string(),
  /** `error` if either side failed, else `ok` if either succeeded or finished with an `unset` status, else the status as derived. */
  status: z.string().nullable(),
  /** Same rule as `ActionTotals.remoteCalls`. */
  remote: z.boolean(),
  /** Sides that reported it, `client` and/or `server`. */
  sides: z.array(z.enum(["client", "server"])),
  /** The user id as received; null when the call names none (unattributed). */
  userRef: z.string().nullable(),
  /** The agent of the call's turn (`AgentRef.id`); null when the call is in no turn. */
  agentId: z.string().nullable(),
  /** Stable id of the conversation for links; null with no conversation. */
  conversationRef: z.string().nullable(),
  /** The conversation id as emitted by the instrumentation; null with no conversation. */
  conversationKey: z.string().nullable(),
  /** Title the instrumentation declared for the conversation; null when it declared none. */
  conversationTitle: z.string().nullable(),
  /** Stable id of the turn for links; null when the call is in no turn. */
  turnRef: z.string().nullable(),
  /** ISO 8601, start of the call. */
  occurredAt: isoDateTime,
  /** What the call did, observed: `write` if any operation inside it wrote. */
  access: operationAccessSchema.nullable(),
  /** Milliseconds from the first start to the last end of the call's sides; null when no span reported them. */
  durationMs: z.number().nullable(),
});
export type ActionCall = z.infer<typeof actionCallSchema>;

/** Response of `GET .../actions/calls`: newest first. */
export const actionCallPageSchema = pageOutput(actionCallSchema).extend({
  unavailable: z.string().nullable(),
});
export type ActionCallPage = z.infer<typeof actionCallPageSchema>;

// ---------------------------------------------------------------------------------------------
// Tools: GET /api/environments/:environmentId/actions/tools?from&to&agent
// ---------------------------------------------------------------------------------------------

/** Tools listed per response, most calls first. */
export const MAX_TOOLS = 200;
/** Destinations listed per tool, most calls first; `targetCount` says how many there are. */
export const MAX_TARGETS_PER_TOOL = 50;

/** Query of the per-tool view: `from` and `to` are required and at most 30 days apart. */
export const toolStatsQuerySchema = z
  .object({
    ...windowFields,
    agent: agentFilterSchema,
    /** Tools to skip, most calls first: the next page of a list longer than {@link MAX_TOOLS} starts at `nextOffset`. */
    offset: z.number().int().min(0).max(1_000_000).default(0),
  })
  .superRefine(checkWindow);
export type ToolStatsQuery = z.infer<typeof toolStatsQuerySchema>;

/** An endpoint or table a tool reached: one line per distinct destination (template, derived flag). */
const nullableText = z.string().nullable();
const toolTargetSchema = z.object({
  protocol: z.enum(["http", "db", "mcp"]),
  /** HTTP method, database operation or MCP method. */
  method: nullableText,
  /** HTTP host or MCP server (its name); null for a database. */
  host: nullableText,
  /** Database system. */
  system: nullableText,
  /** Route template (or the table, or the MCP resource); null when the call named none. */
  target: nullableText,
  templateDerived: z.boolean(),
  calls: z.number(),
  /** `write` if any call of the line wrote, else `read` if all read, else `unknown`. */
  access: operationAccessSchema,
});
export type ToolTarget = z.infer<typeof toolTargetSchema>;

/** Median and 95th percentile of the duration of the calls, in milliseconds; null with no duration. */
const durationStatsSchema = z.object({
  medianMs: z.number().nullable(),
  p95Ms: z.number().nullable(),
});

/** Most destinations of one tool a page of the targets read holds. */
const MAX_TARGETS_PAGE = 100;

/**
 * Query of `GET .../actions/tools/targets`: the destinations of one tool, most calls first, a page
 * at a time. Same window rule as the per-tool view: `from` and `to` required, at most 30 days.
 */
export const toolTargetsQuerySchema = z
  .object({
    ...windowFields,
    agent: agentFilterSchema,
    /** The tool name as stored (`unknown` for the unnamed tool). */
    toolName: z.string().min(1).max(4096),
    offset: z.number().int().min(0).max(1_000_000).default(0),
    limit: z
      .number()
      .int()
      .min(1)
      .max(MAX_TARGETS_PAGE)
      .default(MAX_TARGETS_PER_TOOL),
  })
  .superRefine(checkWindow);
export type ToolTargetsQuery = z.infer<typeof toolTargetsQuerySchema>;

export const toolTargetsPageSchema = z.object({
  window: appliedWindowSchema,
  items: z.array(toolTargetSchema),
  /** All distinct destinations of the tool in the window. */
  targetCount: z.number(),
  /** `offset` of the next page; null on the last one. */
  nextOffset: z.number().nullable(),
});
export type ToolTargetsPage = z.infer<typeof toolTargetsPageSchema>;

const toolStatsSchema = z.object({
  /** The tool name as stored: `unknown` is the tool without a name, shown as "Unnamed tool". */
  toolName: z.string(),
  calls: z.number(),
  failures: z.number(),
  /** Calls by what they did, observed: reads, writes and `unknown` (visible, never hidden). */
  reads: z.number(),
  writes: z.number(),
  unknown: z.number(),
  duration: durationStatsSchema,
  /** Destinations the tool's operations reached; model transport is left out. */
  targets: z.array(toolTargetSchema),
  /** All distinct destinations; more than `targets` holds when the list was cut. */
  targetCount: z.number(),
});

export const toolStatsPageSchema = z.object({
  window: appliedWindowSchema,
  items: z.array(toolStatsSchema),
  /** Distinct tools in the window; more than `items` holds when the list was cut. */
  toolCount: z.number(),
  /** `offset` of the next page of tools; null on the last one. */
  nextOffset: z.number().nullable(),
  /** Why the actions cannot be computed (tool calls not received); then no figure is a 0. */
  unavailable: z.string().nullable(),
});
export type ToolStatsPage = z.infer<typeof toolStatsPageSchema>;
