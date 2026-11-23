/**
 * Lineage of the context items of a turn (M12): C4 validity and C6 source state at the time of
 * each retrieval, read from the SQL view `context_item_lineage` (migration 0030, derived tables
 * only, `security_invoker`). Computed at read time with no cache: an observer event that arrives
 * late changes the verdict of the next call. Pure function of the database: the caller opens the
 * tenant transaction (`withTenant`, with the project).
 */
import { and, asc, eq, inArray, sql } from "drizzle-orm";
import { MAX_ITEMS_PER_CALL } from "#shared/agent-read";
import {
  C6_REASON_CODES,
  C6_REASON_STATE,
  C6_STATES,
  LINEAGE_REASON_TEXT,
  LINEAGE_UNLOCKED_BY,
  OBSERVER_LEVELS,
  type C6Coverage,
  type C6ReasonCode,
  type ItemLineage,
  type ObserverLevel,
  type TurnLineage,
} from "#shared/lineage";
import type { MetricsQuery } from "#shared/metrics";
import { contextItem, toolCall, turn } from "../db/schema";
import type { LedgerContext } from "../ledger";
import type { TenantTx } from "../utils/tenant";
import { contextItemLineage as view } from "./views";

/** Turns the JIT off for the transaction: compiling the lineage queries costs more than running them. */
export async function withoutJit(tx: TenantTx): Promise<void> {
  await tx.execute(sql`select set_config('jit', 'off', true)`);
}

/** Lineage of every context item of the turn, in call and rank order (null for a turn that is not in the environment). */
export async function turnLineage(
  tx: TenantTx,
  chain: LedgerContext,
  turnId: number,
): Promise<TurnLineage | null> {
  const [found] = await tx
    .select({ id: turn.id })
    .from(turn)
    .where(
      and(
        eq(turn.tenantId, chain.tenantId),
        eq(turn.projectId, chain.projectId),
        eq(turn.environmentId, chain.environmentId),
        eq(turn.id, turnId),
      ),
    );
  if (found === undefined) return null;
  await withoutJit(tx);
  // The first MAX + 1 items of each call by rank (as the turn detail): the extra one only
  // signals truncation, and the view is evaluated for the kept items only.
  const kept = await tx.execute<{ id: string; pos: string }>(sql`
    select id, pos from (
      select ci.id, row_number() over (partition by ci.tool_call_id order by ci.rank, ci.id) as pos
      from ${contextItem} ci join ${toolCall} tc on tc.id = ci.tool_call_id
      where tc.turn_id = ${turnId}) ranked
    where pos <= ${MAX_ITEMS_PER_CALL + 1}`);
  const truncated = kept.some((k) => Number(k.pos) > MAX_ITEMS_PER_CALL);
  const ids = kept
    .filter((k) => Number(k.pos) <= MAX_ITEMS_PER_CALL)
    .map((k) => Number(k.id));
  if (ids.length === 0) return { turnId, items: [], truncated };
  const rows = await tx
    .select()
    .from(view)
    .where(
      and(
        eq(view.tenantId, chain.tenantId),
        eq(view.projectId, chain.projectId),
        eq(view.environmentId, chain.environmentId),
        eq(view.turnId, turnId),
        inArray(view.contextItemId, ids),
      ),
    )
    .orderBy(asc(view.toolCallId), asc(view.rank), asc(view.contextItemId));
  const items = rows.map((r): ItemLineage => {
    if (C6_REASON_STATE[r.sourceReasonCode] !== r.sourceState) {
      throw new Error(
        `context_item_lineage: reason ${r.sourceReasonCode} does not give state ${r.sourceState}`,
      );
    }
    return {
      contextItemId: r.contextItemId,
      toolCallId: r.toolCallId,
      rank: r.rank,
      kind: r.kind,
      ref: r.itemRef,
      t: r.t === null ? null : new Date(r.t).toISOString(),
      tOrigin: r.tOrigin,
      validity: r.validity,
      validityReasonCode: r.validityReasonCode,
      validityReason: LINEAGE_REASON_TEXT[r.validityReasonCode],
      sourceState: r.sourceState,
      sourceReasonCode: r.sourceReasonCode,
      sourceReason: LINEAGE_REASON_TEXT[r.sourceReasonCode],
      published: {
        sourceName: r.sourceName,
        hash: r.publishedHash,
        version: r.publishedVersion,
        level: r.publishedLevel,
      },
      hashOrigin: r.hashOrigin,
      confidence: r.confidence,
      indexNames: r.indexNames,
      indexEventIds: r.indexEventIds,
      sourceEventIds: r.sourceEventIds,
      evidenceIds: [
        ...new Set([...r.indexEvidenceIds, ...r.sourceEvidenceIds]),
      ].sort((a, b) => a - b),
    };
  });
  return { turnId, items, truncated };
}

/** Items of the turn whose C6 state is known (`current` or `stale`), one per item ref. */
export async function turnKnownC6(
  tx: TenantTx,
  chain: LedgerContext,
  turnId: number,
): Promise<number> {
  await withoutJit(tx);
  const rows = await tx.execute<{ n: number }>(sql`
    select count(distinct item_ref)::int as n from context_item_lineage
    where tenant_id = ${chain.tenantId} and project_id = ${chain.projectId}
      and environment_id = ${chain.environmentId} and turn_id = ${turnId}
      and source_state in ('current', 'stale')`);
  return rows[0]?.n ?? 0;
}

/**
 * True when some retrieved item in the slice has a known C6 state. Stops at the first one: far
 * cheaper than `c6Aggregate` when the answer is yes.
 */
export async function sliceHasKnownC6(
  tx: TenantTx,
  chain: LedgerContext,
  query: Pick<MetricsQuery, "from" | "to" | "agent">,
): Promise<boolean> {
  await withoutJit(tx);
  const rows = await tx.execute<{ found: boolean }>(sql`
    select exists (
      select 1 from turn tu
      join context_item_lineage l on l.turn_id = tu.id
      where tu.tenant_id = ${chain.tenantId} and tu.project_id = ${chain.projectId}
        and tu.environment_id = ${chain.environmentId}
        and l.tenant_id = tu.tenant_id and l.project_id = tu.project_id
        and l.environment_id = tu.environment_id
        and (${query.from ?? null}::timestamptz is null
             or coalesce(tu.started_at, tu.ended_at, tu.created_at) >= ${query.from ?? null}::timestamptz)
        and (${query.to ?? null}::timestamptz is null
             or coalesce(tu.started_at, tu.ended_at, tu.created_at) < ${query.to ?? null}::timestamptz)
        and (${query.agent ?? null}::bigint is null or tu.agent_id = ${query.agent ?? null}::bigint)
        and l.source_state in ('current', 'stale')) as found`);
  return rows[0]?.found === true;
}

/** Row of the grouped C6 aggregate: one per (state, reason, level) plus the source counts. */
type C6GroupRow = {
  state: string | null;
  reason: string | null;
  level: string | null;
  n: number | null;
  sources_retrieved: number;
  sources_known: number;
};

/** C6 of a slice: the figures of the metric and what is known. */
export interface C6Aggregate {
  /** Items with state `stale`. */
  stale: number;
  /** Items with state `current`. */
  current: number;
  coverage: C6Coverage;
}

/** Narrows a string from the database to one of `all`; null when it is none. */
function guard<T extends string>(
  all: readonly T[],
  value: string | null,
): T | null {
  return all.find((a) => a === value) ?? null;
}

/** Totals of the grouped rows: state counts, known items by level and unknown items by reason. */
function foldGroups(rows: readonly C6GroupRow[]) {
  const sums = { stale: 0, current: 0, ambiguous: 0, total: 0 };
  const knownByLevel: Record<ObserverLevel, number> = { N1: 0, N2: 0 };
  const unknown = new Map<C6ReasonCode, number>();
  for (const row of rows) {
    if (row.n === null) continue;
    const state = guard(C6_STATES, row.state);
    const reason = guard(C6_REASON_CODES, row.reason);
    if (state === null || reason === null) {
      throw new Error(`c6_slice: unknown state ${row.state}/${row.reason}`);
    }
    if (C6_REASON_STATE[reason] !== state) {
      throw new Error(
        `c6_slice: reason ${reason} does not give state ${state}`,
      );
    }
    sums.total += row.n;
    if (state === "unknown") {
      unknown.set(reason, (unknown.get(reason) ?? 0) + row.n);
    } else if (state === "ambiguous") sums.ambiguous += row.n;
    else {
      sums[state] += row.n;
      const level = guard(OBSERVER_LEVELS, row.level);
      if (level !== null) knownByLevel[level] += row.n;
    }
  }
  return { ...sums, knownByLevel, unknown };
}

/**
 * C6 of the retrieved items of the environment `chain` in the slice (`from` inclusive, `to`
 * exclusive, agent): one item per (turn, item ref), each distinct item evaluated once (see
 * `c6_slice`). One statement, so one snapshot.
 */
export async function c6Aggregate(
  tx: TenantTx,
  chain: LedgerContext,
  query: Pick<MetricsQuery, "from" | "to" | "agent">,
): Promise<C6Aggregate> {
  await withoutJit(tx);
  const rows = await tx.execute<C6GroupRow>(sql`
    with r as materialized (
      select * from c6_slice(${chain.tenantId}, ${chain.projectId}, ${chain.environmentId},
        ${query.from ?? null}::timestamptz, ${query.to ?? null}::timestamptz,
        ${query.agent ?? null}::bigint)),
    g as (
      select source_state as state, source_reason_code as reason, published_level as level,
             count(*)::int as n
      from r group by 1, 2, 3),
    s as (
      select (count(distinct coalesce(source_key, source_id))
                filter (where source_id is not null))::int as sources_retrieved,
             (count(distinct coalesce(source_key, source_id))
                filter (where source_state in ('current', 'stale')))::int as sources_known
      from r)
    select g.state, g.reason, g.level, g.n, s.sources_retrieved, s.sources_known
    from s left join g on true`);
  const { stale, current, ambiguous, total, knownByLevel, unknown } =
    foldGroups(rows);
  const first = rows[0];
  return {
    stale,
    current,
    coverage: {
      total,
      known: stale + current,
      ambiguous,
      unknown: [...unknown]
        .sort(([a, x], [b, y]) => y - x || a.localeCompare(b))
        .map(([reasonCode, count]) => ({
          reasonCode,
          reason: LINEAGE_REASON_TEXT[reasonCode],
          count,
          unlockedBy: LINEAGE_UNLOCKED_BY[reasonCode] ?? null,
        })),
      knownByLevel,
      sources: {
        known: first?.sources_known ?? 0,
        retrieved: first?.sources_retrieved ?? 0,
      },
    },
  };
}
