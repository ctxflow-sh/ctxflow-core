/**
 * Where a turn sits in its conversation, computed in SQL for the open turn: the totals of the
 * header, the previous and next turn, and a window of neighbours for the tabs. Authoritative on
 * the server, so a client never assembles totals or prev/next from pages of a list. Turns are
 * ordered by (start time, id), the order of the turns list; a turn without a start sorts first.
 * Pure functions of the database: the caller opens the tenant transaction.
 */
import { and, asc, desc, eq, sql, type SQL } from "drizzle-orm";
import type { ConversationContext, TurnSummary } from "#shared/agent-read";
import { turn } from "../db/schema";
import type { LedgerContext } from "../ledger";
import { toTurnSummary } from "../utils/page";
import type { TenantTx } from "../utils/tenant";
import { presentSignals } from "./metrics";
import {
  conversationOmissionCounts,
  conversationOmissionKinds,
  omissionCountsOf,
  turnOmissionCounts,
} from "./omissions";

const EPOCH = new Date(0).toISOString();
const startedKey = sql`coalesce(${turn.startedAt}, ${EPOCH}::timestamptz)`;

/** The turn the context is about. */
export interface OpenTurn {
  id: number;
  conversationId: number;
  startedAt: Date | null;
}

/** Turns of the conversation of `open`, scoped to the environment. */
function inConversation(chain: LedgerContext, open: OpenTurn): SQL {
  return and(
    eq(turn.tenantId, chain.tenantId),
    eq(turn.projectId, chain.projectId),
    eq(turn.environmentId, chain.environmentId),
    eq(turn.conversationId, open.conversationId),
  ) as SQL;
}

/** `(key, id) < (key of open, open id)` for before, `>` for after. */
function relativeTo(open: OpenTurn, side: "before" | "after"): SQL {
  const at = (open.startedAt ?? new Date(0)).toISOString();
  const op = side === "before" ? sql`<` : sql`>`;
  return sql`(${startedKey}, ${turn.id}) ${op} (${at}::timestamptz, ${open.id}::bigint)`;
}

/** The `limit` turns nearest to `open` on one side, nearest first. */
function around(
  tx: TenantTx,
  scope: SQL,
  open: OpenTurn,
  side: "before" | "after",
  limit: number,
): Promise<(typeof turn.$inferSelect)[]> {
  const order =
    side === "before"
      ? [desc(startedKey), desc(turn.id)]
      : [asc(startedKey), asc(turn.id)];
  return tx
    .select()
    .from(turn)
    .where(and(scope, relativeTo(open, side)))
    .orderBy(...order)
    .limit(limit);
}

/** The turn of an environment by id, with its conversation (null when it names none); null when absent. */
export async function findOpenTurn(
  tx: TenantTx,
  chain: LedgerContext,
  turnId: number,
): Promise<
  (Omit<OpenTurn, "conversationId"> & { conversationId: number | null }) | null
> {
  const [row] = await tx
    .select({
      id: turn.id,
      conversationId: turn.conversationId,
      startedAt: turn.startedAt,
    })
    .from(turn)
    .where(
      and(
        eq(turn.tenantId, chain.tenantId),
        eq(turn.projectId, chain.projectId),
        eq(turn.environmentId, chain.environmentId),
        eq(turn.id, turnId),
      ),
    );
  return row ?? null;
}

/** Totals, position, prev and next turn and the omissions of the whole conversation of `open`. */
export async function conversationContext(
  tx: TenantTx,
  chain: LedgerContext,
  open: OpenTurn,
): Promise<ConversationContext> {
  const scope = inConversation(chain, open);
  const [totals] = await tx
    .select({
      turnCount: sql<number>`count(*)::int`,
      before: sql<number>`(count(*) filter (where ${relativeTo(open, "before")}))::int`,
      startedAt: sql<Date | null>`min(${turn.startedAt})`,
      endedAt: sql<Date | null>`max(${turn.endedAt})`,
    })
    .from(turn)
    .where(scope);
  const { available } = await conversationOmissionKinds(
    tx,
    chain,
    await presentSignals(tx, chain),
  );
  const counts = await conversationOmissionCounts(
    tx,
    chain,
    [open.conversationId],
    available,
  );
  const times = (d: Date | string | null): string | null =>
    d === null ? null : new Date(d).toISOString();
  return {
    turnCount: totals?.turnCount ?? 1,
    position: (totals?.before ?? 0) + 1,
    prevTurnId: (await around(tx, scope, open, "before", 1))[0]?.id ?? null,
    nextTurnId: (await around(tx, scope, open, "after", 1))[0]?.id ?? null,
    startedAt: times(totals?.startedAt ?? null),
    endedAt: times(totals?.endedAt ?? null),
    omissionsByKind: omissionCountsOf(
      new Set(available),
      counts.get(open.conversationId),
    ),
  };
}

/** Up to `radius` turns before and after `open`, and `open` itself, in order, with their omissions by kind. */
export async function turnNeighbours(
  tx: TenantTx,
  chain: LedgerContext,
  open: OpenTurn,
  radius: number,
): Promise<TurnSummary[]> {
  const scope = inConversation(chain, open);
  const [self] = await tx
    .select()
    .from(turn)
    .where(and(scope, eq(turn.id, open.id)));
  const rows = [
    ...(await around(tx, scope, open, "before", radius)).reverse(),
    ...(self ? [self] : []),
    ...(await around(tx, scope, open, "after", radius)),
  ];
  const { available } = await conversationOmissionKinds(
    tx,
    chain,
    await presentSignals(tx, chain),
  );
  const counts = await turnOmissionCounts(
    tx,
    chain,
    rows.map((r) => r.id),
    available,
  );
  const kinds = new Set(available);
  return rows.map((r) =>
    toTurnSummary(r, omissionCountsOf(kinds, counts.get(r.id))),
  );
}
