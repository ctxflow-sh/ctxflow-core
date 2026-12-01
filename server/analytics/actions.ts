/**
 * Actions per end user (M08 T3): tool calls (kind `tool`) grouped by the user the turn names. The
 * unit is the logical call: the client and the server call of a pair count once (same rule as the
 * `tool_failed` omission). Reads the derived tables only; calls whose turn names no user are the
 * "unattributed" bucket. Pure function of the database: the caller opens the tenant transaction.
 */
import { z } from "zod";
import { and, desc, eq, isNull, lte, max, sql, type SQL } from "drizzle-orm";
import type {
  ActionCall,
  ActionSide,
  ActionCallPage,
  ActionCallsQuery,
  ActionTotals,
  ActionUsersPage,
  ActionUsersQuery,
} from "#shared/actions";
import { conversation, principal, toolCall, turn } from "../db/schema";
import { conversationTopics } from "./display-facts";
import type { LedgerContext } from "../ledger";
import {
  decodeCountCursor,
  decodeJsonCursor,
  encodeCountCursor,
  validCursorTime,
} from "../utils/page";
import type { TenantTx } from "../utils/tenant";
import { requireTurnRef, turnRefs } from "./refs";
import { presentSignals, unavailableReason } from "./metrics";
import {
  findPrincipal,
  isToolCall,
  logicalCallKey,
  logicalToolCall,
} from "./slice";

/** Calls need S3 (tools); a breakdown by user also needs S2 (identity), as M4 does. */
const NEEDS_CALLS = { requires: ["S3"] } as const;
const NEEDS_CALLS_BY_USER = { requires: ["S2", "S3"] } as const;

/** Tools listed in the summary of the actions. */
const TOP_TOOLS = 10;

/** S2 can be unlocked by a conversation id alone, so the note says it. */
const S2_NOTE =
  " (S2 can come from session.id / gen_ai.conversation.id alone; the per-user breakdown also needs user.id)";

/** Event time of a turn, the expression of the index `turn_occurred_idx`. */
const occurredAt = sql`coalesce(${turn.startedAt}, ${turn.endedAt}, ${turn.createdAt})`;

/** Reason the actions are unavailable in the environment, null when they can be computed. */
async function unavailableActions(
  tx: TenantTx,
  chain: LedgerContext,
  byUser: boolean,
): Promise<string | null> {
  const present = await presentSignals(tx, chain);
  const reason = unavailableReason(
    byUser ? NEEDS_CALLS_BY_USER : NEEDS_CALLS,
    present,
    false,
  );
  return reason !== null && byUser && !present.has("S2")
    ? `${reason}${S2_NOTE}`
    : reason;
}

/**
 * One row per logical call of the slice (turn plus pair, or the call alone without a pair), with
 * the turn's user, agent and conversation. `having` filters on the aggregated columns (cursor).
 */
function logicalCalls(
  tx: TenantTx,
  chain: LedgerContext,
  query: Pick<ActionUsersQuery, "from" | "to" | "agent">,
  extra: { where?: SQL[]; having?: SQL; maxCallId?: number },
) {
  const callKey = logicalCallKey;
  const filters: SQL[] = [
    eq(toolCall.tenantId, chain.tenantId),
    eq(toolCall.projectId, chain.projectId),
    eq(toolCall.environmentId, chain.environmentId),
    ...(query.from === undefined
      ? []
      : [
          sql`${occurredAt} >= ${new Date(query.from).toISOString()}::timestamptz`,
        ]),
    ...(query.to === undefined
      ? []
      : [
          sql`${occurredAt} < ${new Date(query.to).toISOString()}::timestamptz`,
        ]),
    ...(query.agent === undefined ? [] : [eq(turn.agentId, query.agent)]),
    ...(extra.maxCallId === undefined
      ? []
      : [lte(toolCall.id, extra.maxCallId)]),
    ...(extra.where ?? []),
  ];
  return tx
    .select({
      id: sql<number>`min(${toolCall.id})`.mapWith(Number).as("call_id"),
      turnId: turn.id,
      turnSeq: turn.seq,
      conversationId: turn.conversationId,
      agentId: turn.agentId,
      principalId: turn.principalId,
      occurredAt: sql<Date>`${occurredAt}`.as("occurred_at"),
      occurredAtText: sql<string>`${occurredAt}::text`.as("occurred_at_text"),
      toolName:
        sql<string>`(array_agg(${toolCall.toolName} order by ${isToolCall} desc, (${toolCall.side} = 'server') desc, ${toolCall.id}))[1]`.as(
          "tool_name",
        ),
      sides:
        sql<string>`string_agg(distinct ${toolCall.side}, ',' order by ${toolCall.side})`.as(
          "sides",
        ),
      remote:
        sql<boolean>`(bool_or(${toolCall.remote}) or bool_or(${toolCall.side} = 'server'))`.as(
          "remote",
        ),
      failed: sql<boolean>`bool_or(${toolCall.status} = 'error')`.as("failed"),
      status: sql<
        string | null
      >`case when bool_or(${toolCall.status} = 'error') then 'error' when bool_or(${toolCall.status} = 'ok') then 'ok' else max(${toolCall.status}) end`.as(
        "status",
      ),
    })
    .from(toolCall)
    .innerJoin(
      turn,
      and(
        eq(turn.id, toolCall.turnId),
        eq(turn.tenantId, toolCall.tenantId),
        eq(turn.projectId, toolCall.projectId),
        eq(turn.environmentId, toolCall.environmentId),
      ),
    )
    .where(and(...filters))
    .groupBy(
      turn.id,
      turn.seq,
      turn.conversationId,
      turn.agentId,
      turn.principalId,
      occurredAt,
      callKey,
    )
    .having(and(logicalToolCall, extra.having));
}

interface TotalsRow {
  calls: number;
  failures: number;
  remoteCalls: number;
  lastCallAt: string | null;
}

/** Wire form of a totals row; `lastCallAt` as the database prints it becomes ISO 8601. */
function toTotals(row: TotalsRow | undefined): ActionTotals {
  const calls = row?.calls ?? 0;
  const remoteCalls = row?.remoteCalls ?? 0;
  return {
    calls,
    failures: row?.failures ?? 0,
    remoteCalls,
    localCalls: calls - remoteCalls,
    lastCallAt:
      row?.lastCallAt == null ? null : new Date(row.lastCallAt).toISOString(),
  };
}

/** Decoded cursor of a user page: (calls, user id) of the last row and the call-id bound of the first page. */
function decodeUsersCursor(cursor: string) {
  const { count: n, key, asOf } = decodeCountCursor(cursor);
  const id = Number(key);
  if (!Number.isSafeInteger(id)) {
    throw createError({ statusCode: 400, statusMessage: "Invalid cursor" });
  }
  return { n, id, asOf };
}

const totalsJson = z.object({
  calls: z.number(),
  failures: z.number(),
  remoteCalls: z.number(),
  lastCallAt: z.string().nullable(),
});
const usersJson = z.object({
  rows: z.array(
    totalsJson.extend({ principalId: z.number(), userRef: z.string() }),
  ),
  unattributed: totalsJson,
  all: totalsJson.extend({ users: z.number() }).nullable(),
  byTool: z
    .array(
      z.object({
        toolName: z.string(),
        calls: z.number(),
        failures: z.number(),
      }),
    )
    .nullable(),
});

/** SQL of the totals of a group of rows of the CTE `calls` (`alias` is the table alias). */
const totalsSql = (alias: string) => {
  const a = sql.raw(alias);
  return sql`count(*)::int as "calls", (count(*) filter (where ${a}.failed))::int as "failures", (count(*) filter (where ${a}.remote))::int as "remoteCalls", (max(${a}.occurred_at_text::timestamptz))::text as "lastCallAt"`;
};

/**
 * Users of the environment `chain` with their calls and failures in the slice, most calls first
 * (keyset on calls, then user id), plus the unattributed bucket. The cursor carries the highest
 * call id of the first page: later pages ignore calls that arrived after it, so the order holds.
 * The logical calls are computed once (one CTE, one statement); the whole-slice `summary` is only
 * computed on the first page (no cursor): later pages have `summary: null`.
 */
export async function listActionUsers(
  tx: TenantTx,
  chain: LedgerContext,
  query: ActionUsersQuery,
): Promise<ActionUsersPage> {
  const unavailable = await unavailableActions(tx, chain, true);
  if (unavailable !== null) {
    return {
      items: [],
      nextCursor: null,
      summary: null,
      unattributed: null,
      unavailable,
    };
  }
  const after =
    query.cursor === undefined ? null : decodeUsersCursor(query.cursor);
  let maxCallId = after?.asOf;
  if (maxCallId === undefined) {
    const [head] = await tx
      .select({ id: max(toolCall.id) })
      .from(toolCall)
      .where(
        and(
          eq(toolCall.tenantId, chain.tenantId),
          eq(toolCall.projectId, chain.projectId),
          eq(toolCall.environmentId, chain.environmentId),
        ),
      );
    maxCallId = head?.id ?? 0;
  }
  const calls = tx
    .$with("calls")
    .as(logicalCalls(tx, chain, query, { maxCallId }));
  const cte = sql.raw('"calls"');
  const havingAfter =
    after === null
      ? sql``
      : sql`having (count(*) < ${after.n} or (count(*) = ${after.n} and p.id > ${after.id}))`;
  const first = after === null;
  const rowsSql = sql`(select coalesce(json_agg(r), '[]'::json) from (select p.id as "principalId", p.user_ref as "userRef", ${totalsSql("c")} from ${cte} c join ${principal} p on p.id = c.principal_id group by p.id, p.user_ref ${havingAfter} order by count(*) desc, p.id limit ${query.limit + 1}) r)`;
  const unattributedSql = sql`(select row_to_json(t) from (select ${totalsSql("c")} from ${cte} c where c.principal_id is null) t)`;
  const allSql = first
    ? sql`(select row_to_json(t) from (select ${totalsSql("c")}, count(distinct c.principal_id)::int as "users" from ${cte} c) t)`
    : sql`null::json`;
  const byToolSql = first
    ? sql`(select coalesce(json_agg(t), '[]'::json) from (select c.tool_name as "toolName", count(*)::int as "calls", (count(*) filter (where c.failed))::int as "failures" from ${cte} c group by c.tool_name order by count(*) desc, c.tool_name limit ${TOP_TOOLS}) t)`
    : sql`null::json`;
  const [row] = await tx
    .with(calls)
    .select({
      rows: sql<unknown>`${rowsSql}`,
      unattributed: sql<unknown>`${unattributedSql}`,
      all: sql<unknown>`${allSql}`,
      byTool: sql<unknown>`${byToolSql}`,
    })
    .from(sql`(select 1) as "one"`);
  const data = usersJson.parse(row);
  const page = data.rows.slice(0, query.limit);
  const last = page.at(-1);
  return {
    summary:
      data.all === null || data.byTool === null
        ? null
        : {
            totals: toTotals(data.all),
            users: data.all.users,
            byTool: data.byTool,
          },
    items: page.map((r) => ({ userRef: r.userRef, ...toTotals(r) })),
    nextCursor:
      data.rows.length > query.limit && last
        ? encodeCountCursor(last.calls, String(last.principalId), maxCallId)
        : null,
    unattributed: toTotals(data.unattributed),
    unavailable: null,
  };
}

/** Narrows a side as stored (`client` or `server`). */
function isSide(side: string): side is ActionSide {
  return side === "client" || side === "server";
}

/** Filter for the calls after the cursor `[time text, id]`; throws 400 on any other cursor. */
function callsAfter(cursor: string): SQL {
  const [time, id] = decodeJsonCursor(cursor);
  if (
    typeof time !== "string" ||
    !validCursorTime(time) ||
    typeof id !== "number" ||
    !Number.isSafeInteger(id)
  ) {
    throw createError({ statusCode: 400, statusMessage: "Invalid cursor" });
  }
  const at = sql`${time}::timestamptz`;
  return sql`(${occurredAt} < ${at} or (${occurredAt} = ${at} and min(${toolCall.id}) < ${id}))`;
}

/**
 * Logical calls of the environment `chain`, newest first (keyset on event time, call id), for a
 * user (`user`), the unattributed bucket (`unattributed`) or all. An unknown user gives an empty page.
 */
export async function listActionCalls(
  tx: TenantTx,
  chain: LedgerContext,
  query: ActionCallsQuery,
): Promise<ActionCallPage> {
  const unavailable = await unavailableActions(
    tx,
    chain,
    query.user !== undefined || query.unattributed === true,
  );
  if (unavailable !== null) {
    return { items: [], nextCursor: null, unavailable };
  }
  const where: SQL[] = [];
  if (query.user !== undefined) {
    const principalId = await findPrincipal(tx, chain, query.user);
    if (principalId === null) {
      return { items: [], nextCursor: null, unavailable: null };
    }
    where.push(eq(turn.principalId, principalId));
  } else if (query.unattributed === true) {
    where.push(isNull(turn.principalId));
  }
  const sq = logicalCalls(tx, chain, query, {
    where,
    having: query.cursor === undefined ? undefined : callsAfter(query.cursor),
  })
    .orderBy(desc(occurredAt), desc(sql`min(${toolCall.id})`))
    .limit(query.limit + 1)
    .as("calls");
  const rows = await tx
    .select({
      id: sq.id,
      toolName: sq.toolName,
      status: sq.status,
      remote: sq.remote,
      sides: sq.sides,
      userRef: principal.userRef,
      agentId: sq.agentId,
      conversationId: sq.conversationId,
      conversationRef: conversation.ref,
      conversationKey: conversation.conversationKey,
      conversationFirstSeen: conversation.firstSeen,
      conversationTitle: conversation.title,
      turnId: sq.turnId,
      turnSeq: sq.turnSeq,
      occurredAt: sq.occurredAt,
      occurredAtText: sq.occurredAtText,
    })
    .from(sq)
    .leftJoin(principal, eq(principal.id, sq.principalId))
    .leftJoin(conversation, eq(conversation.id, sq.conversationId))
    .orderBy(desc(sq.occurredAt), desc(sq.id));
  const page = rows.slice(0, query.limit);
  const last = page.at(-1);
  const turnRefByTurn = await turnRefs(
    tx,
    chain,
    page.map((r) => r.turnId),
  );
  // One aggregate statement for the conversations of the page, never one per row.
  const topics = await conversationTopics(tx, chain, [
    ...new Set(
      page.flatMap((r) =>
        r.conversationId === null ? [] : [r.conversationId],
      ),
    ),
  ]);
  return {
    items: page.map((r): ActionCall => ({
      id: r.id,
      toolName: r.toolName,
      status: r.status,
      remote: r.remote,
      sides: r.sides.split(",").filter(isSide),
      userRef: r.userRef,
      agentId: r.agentId,
      conversationId: r.conversationId,
      conversationRef: r.conversationRef,
      conversationKey: r.conversationKey,
      conversationTopics:
        r.conversationId === null
          ? null
          : (topics.get(r.conversationId) ?? null),
      conversationFirstSeen: r.conversationFirstSeen?.toISOString() ?? null,
      conversationTitle: r.conversationTitle,
      turnId: r.turnId,
      turnRef: requireTurnRef(turnRefByTurn, r.turnId),
      turnSeq: r.turnSeq,
      occurredAt: new Date(r.occurredAtText).toISOString(),
    })),
    nextCursor:
      rows.length > query.limit && last
        ? Buffer.from(JSON.stringify([last.occurredAtText, last.id])).toString(
            "base64url",
          )
        : null,
    unavailable: null,
  };
}
