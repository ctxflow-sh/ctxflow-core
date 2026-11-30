import { z } from "zod";
import {
  pageQuerySchema,
  type ConversationTopics,
  type Page,
} from "./agent-read";
import { metricsQuerySchema } from "./metrics";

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
}

/** Response of `GET .../actions/calls`: newest first. */
export interface ActionCallPage extends Page<ActionCall> {
  unavailable: string | null;
}
