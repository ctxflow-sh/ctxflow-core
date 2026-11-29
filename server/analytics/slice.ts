import { and, eq, gte, lt, sql, type SQL } from "drizzle-orm";
import type { PgColumn } from "drizzle-orm/pg-core";
import type { MetricsQuery } from "#shared/metrics";
import { agent, principal, toolCall } from "../db/schema";
import type { LedgerContext } from "../ledger";
import { RETRIEVAL_SPAN } from "../semconv/generated";
import type { TenantTx } from "../utils/tenant";

/** Filters that pin a table with the chain-key columns to the environment `chain`. */
export function inChain(
  table: Pick<SliceColumns, "tenantId" | "projectId" | "environmentId">,
  chain: LedgerContext,
): SQL[] {
  return [
    eq(table.tenantId, chain.tenantId),
    eq(table.projectId, chain.projectId),
    eq(table.environmentId, chain.environmentId),
  ];
}

/** The columns every analytics view has for slicing: chain key, time of the turn and agent. */
interface SliceColumns {
  tenantId: PgColumn;
  projectId: PgColumn;
  environmentId: PgColumn;
  occurredAt: PgColumn;
  agentId: PgColumn;
}

/**
 * Filters of an environment slice: the chain key, `from` inclusive and `to` exclusive on the event
 * time of the turn, and the agent. They are filters on `turn` once the view is expanded.
 */
export function sliceFilters(
  view: SliceColumns,
  chain: LedgerContext,
  query: Pick<MetricsQuery, "from" | "to" | "agent">,
): SQL[] {
  const filters: SQL[] = [
    eq(view.tenantId, chain.tenantId),
    eq(view.projectId, chain.projectId),
    eq(view.environmentId, chain.environmentId),
  ];
  if (query.from !== undefined)
    filters.push(gte(view.occurredAt, new Date(query.from)));
  if (query.to !== undefined)
    filters.push(lt(view.occurredAt, new Date(query.to)));
  if (query.agent !== undefined) filters.push(eq(view.agentId, query.agent));
  return filters;
}

/** Throws 404 unless the agent belongs to the environment `chain` (an `agent` filter must exist). */
export async function requireAgent(
  tx: TenantTx,
  chain: LedgerContext,
  agentId: number,
): Promise<void> {
  const [found] = await tx
    .select({ id: agent.id })
    .from(agent)
    .where(
      and(
        eq(agent.tenantId, chain.tenantId),
        eq(agent.projectId, chain.projectId),
        eq(agent.environmentId, chain.environmentId),
        eq(agent.id, agentId),
      ),
    );
  if (found === undefined) {
    throw createError({ statusCode: 404, statusMessage: "Agent not found" });
  }
}

/** Id of the user `userRef` (the user id as received) in the environment `chain`; null when unknown. */
export async function findPrincipal(
  tx: TenantTx,
  chain: LedgerContext,
  userRef: string,
): Promise<number | null> {
  const [found] = await tx
    .select({ id: principal.id })
    .from(principal)
    .where(
      and(
        eq(principal.tenantId, chain.tenantId),
        eq(principal.projectId, chain.projectId),
        eq(principal.environmentId, chain.environmentId),
        eq(principal.userRef, userRef),
      ),
    );
  return found?.id ?? null;
}

/**
 * Key of a logical tool call inside a turn: `pair:<pair_id>` for the client and server calls of
 * one pair (they count once), `call:<id>` for a call without a pair. The same expression as the
 * `omission` view (migration 0025). Group by `(turn_id, key)`.
 */
export const logicalCallKey = sql<string>`case when ${toolCall.pairId} is null then 'call:' || ${toolCall.id}::text else 'pair:' || ${toolCall.pairId} end`;

/** `RETRIEVAL_SPAN` as an SQL literal (a constant, so a `group by` can repeat the expression). */
export const RETRIEVAL_SPAN_SQL = sql.raw(`'${RETRIEVAL_SPAN}'`);

/**
 * The one definition of a tool call, for every count (Health, Tools, Usage, failed tools): a row of
 * kind `tool`, or of kind `retrieval` with a name of its own (a native or MCP tool that returns
 * items, shown as a tool and also as a retrieval). The generic `retrieval` span of a framework and
 * `rerank` are not tool calls. `RETRIEVAL_SPAN` is the literal `'retrieval'` of the `omission` view
 * and of `metric_m4` (migration 0050) and of the S3 signal (`normalize/signals.ts`).
 *
 * It is judged on the logical call, not on a row: use {@link logicalToolCall} in a `having` over
 * `(turn_id, logicalCallKey)`, so a failing row that is no tool row still fails its call.
 */
export const isToolCall = sql<boolean>`(coalesce(${toolCall.kind}, 'tool') = 'tool' or (${toolCall.kind} = 'retrieval' and ${toolCall.toolName} <> ${RETRIEVAL_SPAN_SQL}))`;

/** `having` of a group by `(turn_id, logicalCallKey)`: the logical call has a tool-call row. */
export const logicalToolCall = sql<boolean>`bool_or(${isToolCall})`;
