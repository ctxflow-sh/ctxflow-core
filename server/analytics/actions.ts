/**
 * Actions per end user (M08 T3): tool calls (kind `tool`) grouped by the user the turn names. The
 * unit is the logical call: the client and the server call of a pair count once (same rule as the
 * `tool_failed` omission). Reads the derived tables only; calls whose turn names no user are the
 * "unattributed" bucket. Pure function of the database: the caller opens the tenant transaction.
 */
import { and, count, desc, eq, isNull, sql, type SQL } from "drizzle-orm";
import type {
  ActionCall,
  ActionCallPage,
  ActionCallsQuery,
  ActionTotals,
  ActionUsersPage,
  ActionUsersQuery,
} from "#shared/actions";
import { principal, toolCall, turn } from "../db/schema";
import type { LedgerContext } from "../ledger";
import { decodeJsonCursor } from "../utils/page";
import type { TenantTx } from "../utils/tenant";
import { presentSignals, unavailableReason } from "./metrics";
import { findPrincipal } from "./slice";

/** Tool calls need S3; without it every figure would be a false 0. */
const NEEDS_TOOL_CALLS = { requires: ["S3"] } as const;

/** Event time of a turn, the expression of the index `turn_occurred_idx`. */
const occurredAt = sql`coalesce(${turn.startedAt}, ${turn.endedAt}, ${turn.createdAt})`;

/** The time of a cursor as Postgres prints a timestamptz (`2026-11-18 18:24:05.729+00`). */
const CURSOR_TIME =
  /^\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}(\.\d{1,6})?[+-](0\d|1[0-5])(:[0-5]\d)?$/;

/** Reason the actions are unavailable in the environment, null when they can be computed. */
async function unavailableActions(
  tx: TenantTx,
  chain: LedgerContext,
): Promise<string | null> {
  return unavailableReason(
    NEEDS_TOOL_CALLS,
    await presentSignals(tx, chain),
    false,
  );
}

/**
 * One row per logical call of the slice (turn plus pair, or the call alone without a pair), with
 * the turn's user, agent and conversation. `having` filters on the aggregated columns (cursor).
 */
function logicalCalls(
  tx: TenantTx,
  chain: LedgerContext,
  query: Pick<ActionUsersQuery, "from" | "to" | "agent">,
  extra: { where?: SQL[]; having?: SQL },
) {
  const callKey = sql`coalesce(${toolCall.pairId}, ${toolCall.id}::text)`;
  const filters: SQL[] = [
    eq(toolCall.tenantId, chain.tenantId),
    eq(toolCall.projectId, chain.projectId),
    eq(toolCall.environmentId, chain.environmentId),
    sql`coalesce(${toolCall.kind}, 'tool') = 'tool'`,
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
    ...(extra.where ?? []),
  ];
  return tx
    .select({
      id: sql<number>`min(${toolCall.id})`.mapWith(Number).as("call_id"),
      turnId: turn.id,
      conversationId: turn.conversationId,
      agentId: turn.agentId,
      principalId: turn.principalId,
      occurredAt: sql<Date>`${occurredAt}`.as("occurred_at"),
      occurredAtText: sql<string>`${occurredAt}::text`.as("occurred_at_text"),
      toolName:
        sql<string>`(array_agg(${toolCall.toolName} order by (${toolCall.side} = 'server') desc, ${toolCall.id}))[1]`.as(
          "tool_name",
        ),
      sides: sql<string>`string_agg(distinct ${toolCall.side}, ',')`.as(
        "sides",
      ),
      remote: sql<boolean>`bool_or(${toolCall.remote})`.as("remote"),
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
      turn.conversationId,
      turn.agentId,
      turn.principalId,
      occurredAt,
      callKey,
    )
    .having(extra.having);
}

type Logical = ReturnType<typeof logicalCalls>;

/** Totals of one group of logical calls, as the outer query selects them. */
function totalsColumns(sq: ReturnType<Logical["as"]>) {
  return {
    calls: count(),
    failures: sql<number>`count(*) filter (where ${sq.failed})`.mapWith(Number),
    remoteCalls: sql<number>`count(*) filter (where ${sq.remote})`.mapWith(
      Number,
    ),
    lastCallAt: sql<
      string | null
    >`max(${sq.occurredAtText}::timestamptz)::text`,
  };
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

/** Keyset position of a user page: (calls, user id), most calls first. */
function usersAfter(cursor: string, calls: SQL, principalId: SQL): SQL {
  const [n, id] = decodeJsonCursor(cursor);
  if (
    typeof n !== "number" ||
    !Number.isSafeInteger(n) ||
    typeof id !== "number" ||
    !Number.isSafeInteger(id)
  ) {
    throw createError({ statusCode: 400, statusMessage: "Invalid cursor" });
  }
  return sql`(${calls} < ${n} or (${calls} = ${n} and ${principalId} > ${id}))`;
}

/**
 * Users of the environment `chain` with their calls and failures in the slice, most calls first
 * (keyset on calls, then user id), plus the unattributed bucket.
 */
export async function listActionUsers(
  tx: TenantTx,
  chain: LedgerContext,
  query: ActionUsersQuery,
): Promise<ActionUsersPage> {
  const unavailable = await unavailableActions(tx, chain);
  if (unavailable !== null) {
    return { items: [], nextCursor: null, unattributed: null, unavailable };
  }
  const sq = logicalCalls(tx, chain, query, {}).as("calls");
  const cols = totalsColumns(sq);
  const rows = await tx
    .select({
      principalId: principal.id,
      userRef: principal.userRef,
      ...cols,
    })
    .from(sq)
    .innerJoin(principal, eq(principal.id, sq.principalId))
    .groupBy(principal.id, principal.userRef)
    .having(
      query.cursor === undefined
        ? undefined
        : usersAfter(query.cursor, sql`count(*)`, sql`${principal.id}`),
    )
    .orderBy(desc(count()), principal.id)
    .limit(query.limit + 1);
  const [unattributed] = await tx
    .select(cols)
    .from(sq)
    .where(isNull(sq.principalId));
  const page = rows.slice(0, query.limit);
  const last = page.at(-1);
  return {
    items: page.map((r) => ({ userRef: r.userRef, ...toTotals(r) })),
    nextCursor:
      rows.length > query.limit && last
        ? Buffer.from(JSON.stringify([last.calls, last.principalId])).toString(
            "base64url",
          )
        : null,
    unattributed: toTotals(unattributed),
    unavailable: null,
  };
}

/** Filter for the calls after the cursor `[time text, id]`; throws 400 on any other cursor. */
function callsAfter(cursor: string): SQL {
  const [time, id] = decodeJsonCursor(cursor);
  if (
    typeof time !== "string" ||
    !CURSOR_TIME.test(time) ||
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
  const unavailable = await unavailableActions(tx, chain);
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
      turnId: sq.turnId,
      occurredAt: sq.occurredAt,
      occurredAtText: sq.occurredAtText,
    })
    .from(sq)
    .leftJoin(principal, eq(principal.id, sq.principalId))
    .orderBy(desc(sq.occurredAt), desc(sq.id));
  const page = rows.slice(0, query.limit);
  const last = page.at(-1);
  return {
    items: page.map((r): ActionCall => ({
      id: r.id,
      toolName: r.toolName,
      status: r.status,
      remote: r.remote,
      sides: r.sides.split(","),
      userRef: r.userRef,
      agentId: r.agentId,
      conversationId: r.conversationId,
      turnId: r.turnId,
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
