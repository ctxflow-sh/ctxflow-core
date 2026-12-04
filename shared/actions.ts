import { z } from "zod";
import {
  pageQuerySchema,
  type ConversationTopics,
  type Page,
} from "./agent-read";
import { metricsQuerySchema } from "./metrics";
import {
  checkWindow,
  windowFields,
  type AppliedWindow,
} from "./call-operations";
import type { OperationAccess } from "./operation-access";
import type { SpanLink } from "./trace-read";

/**
 * Actions per end user (M08 T3): the tool calls of the agent (kind `tool`, not retrieval or
 * rerank) grouped by the user the turn names (`user.id`, identity C3). One action is one logical
 * call: the client and the server call of one pair count once. A call whose turn names no user is
 * in the explicit "unattributed" bucket, never dropped. No verification semantics (M16): this is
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
      unattributed: z.stringbool().optional(),
    })
    .refine((q) => !(q.user !== undefined && q.unattributed === true), {
      message: "`user` and `unattributed` are exclusive",
      path: ["user"],
    }),
);
export type ActionCallsQuery = z.infer<typeof actionCallsQuerySchema>;

/** Calls of a user (or of the unattributed bucket) in the slice. */
export interface ActionTotals {
  /** Logical calls (a client/server pair counts once). */
  calls: number;
  /**
   * Calls with status `error` on either side, among tool calls only (a native retrieval tool is
   * one): a failed generic retrieval or rerank is a `retrieval_failed` omission, not a failure here.
   */
  failures: number;
  /**
   * Calls that cross a process boundary: span kind CLIENT, MCP or RPC, or reported by the server
   * side (a server span is by definition not in-process, even without its client twin).
   */
  remoteCalls: number;
  /** `calls - remoteCalls`: in-process calls. */
  localCalls: number;
  /** ISO 8601, event time of the latest turn with a call; null when there are none. */
  lastCallAt: string | null;
}

interface UserActions extends ActionTotals {
  /** The user id as received (`user.id`); pass it as `user` to list the calls. */
  userRef: string;
}

/**
 * Both endpoints say `unavailable` (reason with the integration that unlocks it, never a 0) when
 * tool calls (S3) are missing; the per-user views (`/users`, `/calls?user=` and
 * `/calls?unattributed=true`) also need identity (S2), like metric M4.
 */

/** Calls and failures of one tool in the slice. */
interface ToolActions {
  toolName: string;
  calls: number;
  failures: number;
}

/** Whole-slice figures above the per-user list: they do not depend on the page. */
export interface ActionsSummary {
  /** All logical calls of the slice, attributed or not. */
  totals: ActionTotals;
  /** Distinct end users with at least one call. */
  users: number;
  /** The tools with most calls, at most 10, most first. */
  byTool: ToolActions[];
}

/** Response of `GET .../actions/users`: users by calls, most first. */
export interface ActionUsersPage extends Page<UserActions> {
  /**
   * Whole-slice summary (it does not depend on the page). Only the first page (no `cursor`) has
   * it: pages after it, and an unavailable environment, have `null`.
   */
  summary: ActionsSummary | null;
  /** Calls whose turn names no user; present on every page. Null when unavailable. */
  unattributed: ActionTotals | null;
  /** Why the actions cannot be computed (tool calls not received); then no figure is a 0. */
  unavailable: string | null;
}

export type ActionSide = "client" | "server";

/** One logical tool call. */
export interface ActionCall {
  /** Smallest tool call id of the pair: stable, and the keyset tie-break. */
  id: number;
  /** The received span of the call, for the trace explorer. */
  span: SpanLink;
  toolName: string;
  /** `error` if either side failed, else `ok` if either succeeded, else the status as derived. */
  status: string | null;
  /** Same rule as `ActionTotals.remoteCalls`. */
  remote: boolean;
  /** Sides that reported it, `client` and/or `server`. */
  sides: ActionSide[];
  /** The user id as received; null when the turn names none (unattributed). */
  userRef: string | null;
  agentId: number | null;
  conversationId: number | null;
  /** Stable id of the conversation for links (`conversation.ref`); null with no conversation. */
  conversationRef: string | null;
  turnId: number;
  /** Stable id of the turn for links (`turn.ref`). */
  turnRef: string;
  /** Order of the turn inside its conversation (`turn.seq`), the number "Turn N" shows; null when it has none. */
  turnSeq: number | null;
  /** The conversation id as emitted by the instrumentation; null with no conversation. */
  conversationKey: string | null;
  /** Raw facts for the conversation name (`displayName`); null with no conversation. */
  conversationTopics: ConversationTopics | null;
  /** ISO 8601 first time the conversation was seen; null with no conversation. */
  conversationFirstSeen: string | null;
  /** Title the instrumentation declared for the conversation; always null until task 5-2. */
  conversationTitle: string | null;
  /** ISO 8601, event time of the turn. */
  occurredAt: string;
  /** What the call did, observed (D17): `write` if either side wrote. Null before the replay of an old chain. */
  access: OperationAccess | null;
  /** Milliseconds from the first start to the last end of the call's sides; null when no span reported them. */
  durationMs: number | null;
}

/** Response of `GET .../actions/calls`: newest first. */
export interface ActionCallPage extends Page<ActionCall> {
  unavailable: string | null;
}

// ---------------------------------------------------------------------------------------------
// Tools: GET /api/environments/:environmentId/actions/tools?from&to&agent (6-2 T12)
// ---------------------------------------------------------------------------------------------

/** Tools listed per response, most calls first. */
export const MAX_TOOLS = 200;
/** Destinations listed per tool, most calls first; `targetCount` says how many there are. */
export const MAX_TARGETS_PER_TOOL = 50;

/** Query of the per-tool view: `from` and `to` are required and at most 30 days apart (D18, AC11). */
export const toolStatsQuerySchema = z
  .object({
    ...windowFields,
    agent: z.coerce.number().int().positive().optional(),
    /** Tools to skip, most calls first: the next page of a list longer than {@link MAX_TOOLS} starts at `nextOffset`. */
    offset: z.coerce.number().int().min(0).max(1_000_000).default(0),
  })
  .superRefine(checkWindow);
export type ToolStatsQuery = z.infer<typeof toolStatsQuerySchema>;

/** An endpoint or table a tool reached: one line per distinct destination (D16 template, derived flag). */
export interface ToolTarget {
  protocol: "http" | "db" | "mcp";
  /** HTTP method, database operation or MCP method. */
  method: string | null;
  /** HTTP host or MCP server (its name); null for a database. */
  host: string | null;
  /** Database system. */
  system: string | null;
  /** Route template (or the table, or the MCP resource); null when the call named none. */
  target: string | null;
  templateDerived: boolean;
  calls: number;
  /** `write` if any call of the line wrote, else `read` if all read, else `unknown`. */
  access: OperationAccess;
}

/** Median and 95th percentile of the duration of the calls (D22), in milliseconds; null with no duration. */
interface DurationStats {
  medianMs: number | null;
  p95Ms: number | null;
}

/** Most destinations of one tool a page of the targets read holds. */
const MAX_TARGETS_PAGE = 100;

/**
 * Query of `GET .../actions/tools/targets`: the destinations of one tool, most calls first, a page
 * at a time. Same window rule as the per-tool view (D18): `from` and `to` required, at most 30 days.
 */
export const toolTargetsQuerySchema = z
  .object({
    ...windowFields,
    agent: z.coerce.number().int().positive().optional(),
    /** The tool name as stored (`unknown` for the unnamed tool). */
    toolName: z.string().min(1).max(4096),
    offset: z.coerce.number().int().min(0).max(1_000_000).default(0),
    limit: z.coerce
      .number()
      .int()
      .min(1)
      .max(MAX_TARGETS_PAGE)
      .default(MAX_TARGETS_PER_TOOL),
  })
  .superRefine(checkWindow);
export type ToolTargetsQuery = z.infer<typeof toolTargetsQuerySchema>;

export interface ToolTargetsPage {
  window: AppliedWindow;
  items: ToolTarget[];
  /** All distinct destinations of the tool in the window. */
  targetCount: number;
  /** `offset` of the next page; null on the last one. */
  nextOffset: number | null;
}

interface ToolStats {
  /** The tool name as stored: `unknown` is the tool without a name, shown as "Unnamed tool" (R5). */
  toolName: string;
  calls: number;
  failures: number;
  /** Calls by what they did, observed: reads, writes and `unknown` (visible, never hidden). */
  reads: number;
  writes: number;
  unknown: number;
  duration: DurationStats;
  /** Destinations the tool's operations reached; model transport is left out (R2). */
  targets: ToolTarget[];
  /** All distinct destinations; more than `targets` holds when the list was cut. */
  targetCount: number;
}

export interface ToolStatsPage {
  window: AppliedWindow;
  items: ToolStats[];
  /** Distinct tools in the window; more than `items` holds when the list was cut. */
  toolCount: number;
  /** `offset` of the next page of tools; null on the last one. */
  nextOffset: number | null;
  /** Why the actions cannot be computed (tool calls not received); then no figure is a 0. */
  unavailable: string | null;
}
