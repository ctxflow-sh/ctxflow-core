/**
 * Lineage of retrieved context items (M12): C4 validity and C6 source state at the time of each
 * retrieval, with the reason. Two read paths over the same rules (`lineage_verdict`, migration
 * 0031): per item, from the view `context_item_lineage` (turn detail), and per slice, from the
 * function `c6_slice` (metric C6, omission counts), which evaluates each distinct item once.
 * Computed at read time with no cache: an observer event that arrives late changes the verdict of
 * the next call. Pure function of the database: the caller opens the tenant transaction
 * (`withTenant`, with the project).
 */
import { and, asc, eq, inArray, sql } from "drizzle-orm";
import { z } from "zod";
import {
  C6_REASON_CODES,
  C6_REASON_STATE,
  C6_STATES,
  c6Unavailable,
  LINEAGE_REASON_TEXT,
  LINEAGE_UNLOCKED_BY,
  OBSERVER_LEVELS,
  type C4ReasonCode,
  type C6Coverage,
  type C6ReasonCode,
  type ItemLineage,
  type LatestSource,
  type VersionFacts,
  type ObserverLevel,
} from "#shared/lineage";
import type { MetricsQuery, Unavailable } from "#shared/metrics";
import { versionKey } from "#shared/version-key";
import type { LedgerContext } from "../ledger";
import { MemoKey } from "../utils/tx-memo";
import type { TenantTx } from "../utils/tenant";
import { contextItemLineage as view } from "./views";

const jitMemo = new MemoKey<void>();

/** Turns the JIT off for the transaction: compiling the lineage queries costs more than running them. */
export async function withoutJit(tx: TenantTx): Promise<void> {
  await jitMemo.run(tx, "", async () => {
    await tx.execute(sql`select set_config('jit', 'off', true)`);
  });
}

/** The unlock text of an `unknown` verdict; null for any other state. */
function unlockedBy(
  state: string,
  code: C4ReasonCode | C6ReasonCode,
): string | null {
  return state === "unknown" ? (LINEAGE_UNLOCKED_BY[code] ?? null) : null;
}

/** The newest source event of a view row as `LatestSource`; null when the source was never observed. */
function latestOf(
  versionFacts: VersionFacts | null,
  r: Pick<
    typeof view.$inferSelect,
    | "latestObservedAt"
    | "latestVersion"
    | "latestHash"
    | "latestDeleted"
    | "latestLevel"
  >,
): LatestSource | null {
  if (
    r.latestObservedAt === null ||
    r.latestDeleted === null ||
    r.latestLevel === null
  ) {
    return null;
  }
  return {
    version: r.latestVersion,
    versionFacts,
    hash: r.latestHash,
    observedAt: new Date(r.latestObservedAt).toISOString(),
    deleted: r.latestDeleted,
    level: r.latestLevel,
  };
}

/**
 * Lineage of the context items `ids` of the turn, by item id (items not in the environment are
 * absent). `versionFacts` gives the facts of a version key (see `versionKey`) in the series of the item's
 * source: the one published at t and the newest one (the series is the caller's to know).
 */
export async function itemLineages(
  tx: TenantTx,
  chain: LedgerContext,
  turnId: number,
  ids: number[],
  versionFacts: (
    contextItemId: number,
    key: string | null,
  ) => VersionFacts | null,
  /** The item's source is known, so `versionFacts` looked its series up. */
  looksUp: (contextItemId: number) => boolean,
): Promise<Map<number, ItemLineage>> {
  const result = new Map<number, ItemLineage>();
  if (ids.length === 0) return result;
  await withoutJit(tx);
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
    .orderBy(asc(view.contextItemId));
  for (const r of rows) {
    if (C6_REASON_STATE[r.sourceReasonCode] !== r.sourceState) {
      throw new Error(
        `context_item_lineage: reason ${r.sourceReasonCode} does not give state ${r.sourceState}`,
      );
    }
    result.set(r.contextItemId, {
      t: r.t === null ? null : new Date(r.t).toISOString(),
      tOrigin: r.tOrigin,
      validity: r.validity,
      validityReasonCode: r.validityReasonCode,
      validityReason: LINEAGE_REASON_TEXT[r.validityReasonCode],
      validityUnlockedBy: unlockedBy(r.validity, r.validityReasonCode),
      sourceState: r.sourceState,
      sourceReasonCode: r.sourceReasonCode,
      sourceReason: LINEAGE_REASON_TEXT[r.sourceReasonCode],
      sourceUnlockedBy: unlockedBy(r.sourceState, r.sourceReasonCode),
      published: {
        sourceName: r.sourceName,
        hash: r.publishedHash,
        version: r.publishedVersion,
        versionFacts: versionFacts(
          r.contextItemId,
          versionKey(r.publishedVersion, r.publishedHash),
        ),
        level: r.publishedLevel,
      },
      hashOrigin: r.hashOrigin,
      versionsLookedUp: looksUp(r.contextItemId),
      latest: latestOf(
        versionFacts(
          r.contextItemId,
          versionKey(r.latestVersion, r.latestHash),
        ),
        r,
      ),
      confidence: r.confidence,
      indexNames: r.indexNames,
      indexEventIds: r.indexEventIds,
      sourceEventIds: r.sourceEventIds,
      evidenceIds: [
        ...new Set([...r.indexEvidenceIds, ...r.sourceEvidenceIds]),
      ].sort((a, b) => a - b),
    });
  }
  return result;
}

/** Scope of a C6 availability check: a slice (dates, agent) of the environment, or one turn. */
export type C6Scope = Pick<MetricsQuery, "from" | "to" | "agent"> & {
  turnId?: number;
};

/**
 * Why C6 cannot be shown in the scope, or null when some retrieved item has a known state. One
 * statement and one pass decide both: the items (one per turn and item ref, the rule of
 * `c6_turn_items`) are evaluated through a shared scan, a probe stops at the first known one, and
 * only when there is none are they counted by reason (from the rows already evaluated).
 */
export async function c6Availability(
  tx: TenantTx,
  chain: LedgerContext,
  scope: C6Scope,
): Promise<Unavailable | null> {
  await withoutJit(tx);
  const from = scope.from ?? null;
  const to = scope.to ?? null;
  const rows = await tx.execute<C6GroupRow>(sql`
    with r as materialized (
      select l.source_state as state, l.source_reason_code as reason
      from turn tu
      cross join lateral c6_turn_items(tu.id) x
      -- One lookup per item, in order, so the probe stops at the first known state (offset 0 keeps
      -- the planner from evaluating the whole view on one side of a hash join).
      cross join lateral (
        select il.source_state, il.source_reason_code from context_item_lineage il
        where il.context_item_id = x.context_item_id and il.turn_id = tu.id
        offset 0) l
      where tu.tenant_id = ${chain.tenantId} and tu.project_id = ${chain.projectId}
        and tu.environment_id = ${chain.environmentId}
        and (${scope.turnId ?? null}::bigint is null or tu.id = ${scope.turnId ?? null}::bigint)
        and (${from}::timestamptz is null
             or coalesce(tu.started_at, tu.ended_at, tu.created_at) >= ${from}::timestamptz)
        and (${to}::timestamptz is null
             or coalesce(tu.started_at, tu.ended_at, tu.created_at) < ${to}::timestamptz)
        and (${scope.agent ?? null}::bigint is null or tu.agent_id = ${scope.agent ?? null}::bigint)),
    k as (select 1 from r where state in ('current', 'stale') limit 1)
    select state, reason, null::text as level, count(*)::int as n
    from r where not exists (select 1 from k) group by 1, 2
    union all
    select null, null, null, 0 where exists (select 1 from k)`);
  if (rows.some((r) => r.state === null)) return null;
  const { total, ambiguous, unknown } = foldGroups(rows);
  return c6Unavailable({
    total,
    known: 0,
    ambiguous,
    unknown: toUnknown(unknown),
    knownByLevel: { N1: 0, N2: 0 },
    sources: { known: 0, retrieved: 0 },
  });
}

/** Row of the grouped C6 aggregate: one per (state, reason, level) plus the source counts. */
type C6GroupRow = {
  state: string | null;
  reason: string | null;
  level: string | null;
  n: number | null;
  sources_retrieved?: number;
  sources_known?: number;
  /** JSON rows of the stale sources (only when asked for). */
  stale_sources?: unknown;
  /** JSON turn counts of the slice (only when asked for). */
  turn_counts?: unknown;
};

/** A source served stale in the slice: the turns it was served in and whether it was deleted. */
interface StaleSource {
  sourceId: string;
  turns: number;
  deleted: boolean;
}

const staleSourcesJson = z.object({
  rows: z.array(
    z.object({ sourceId: z.string(), turns: z.number(), deleted: z.boolean() }),
  ),
  total: z.number(),
});

const turnCountsJson = z.object({
  known: z.number(),
  stale: z.number(),
  byDay: z.array(
    z.object({ day: z.string(), known: z.number(), stale: z.number() }),
  ),
});

/** Turns of the slice by the state of their items, from the same `c6_slice` as the items. */
type StaleTurnCounts = z.infer<typeof turnCountsJson>;

/** C6 of a slice: the figures of the metric and what is known. */
export interface C6Aggregate {
  /** Items with state `stale`. */
  stale: number;
  /** Items with state `current`. */
  current: number;
  coverage: C6Coverage;
  /**
   * With `staleSources`: the sources served stale, most turns first, at most that many, and how
   * many there are in all. Null when not asked for.
   */
  staleSources: { rows: StaleSource[]; total: number } | null;
  /**
   * With `turnCounts`: the turns with an item of known state (`current` or `stale`), those with a
   * `stale` one, and both per UTC day of the turn. Null when not asked for.
   */
  turnCounts: StaleTurnCounts | null;
}

/** Narrows a string from the database to one of `all`; null when it is none. */
function guard<T extends string>(
  all: readonly T[],
  value: string | null,
): T | null {
  return all.find((a) => a === value) ?? null;
}

/** The unknown items by reason, most frequent first, with the text and what unlocks each. */
function toUnknown(
  unknown: ReadonlyMap<C6ReasonCode, number>,
): C6Coverage["unknown"] {
  return [...unknown]
    .sort(([a, x], [b, y]) => y - x || a.localeCompare(b))
    .map(([reasonCode, count]) => ({
      reasonCode,
      reason: LINEAGE_REASON_TEXT[reasonCode],
      count,
      unlockedBy: LINEAGE_UNLOCKED_BY[reasonCode] ?? null,
    }));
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
  options: { staleSources?: number; turnCounts?: boolean } = {},
): Promise<C6Aggregate> {
  await withoutJit(tx);
  // The stale sources come from the same materialized slice: `c6_slice` runs once.
  const staleSources =
    options.staleSources === undefined
      ? sql`null::json`
      : sql`(select json_build_object(
          'rows', coalesce(json_agg(json_build_object(
            'sourceId', x.source_id, 'turns', x.turns, 'deleted', x.deleted)
            order by x.turns desc, x.source_id) filter (where x.rk <= ${options.staleSources}), '[]'::json),
          'total', count(*)::int)
        from (select source_id, count(distinct turn_id)::int as turns,
                     bool_or(source_reason_code = 'source_deleted') as deleted,
                     row_number() over (order by count(distinct turn_id) desc, source_id) as rk
              from r where source_state = 'stale' and source_id is not null
              group by source_id) x)`;
  // Distinct turns over the same `r`: the freshness of the turns costs one pass, not a second `c6_slice`.
  const turnCounts = options.turnCounts
    ? sql`(select json_build_object(
          'known', count(distinct turn_id) filter (where source_state in ('current', 'stale')),
          'stale', count(distinct turn_id) filter (where source_state = 'stale'),
          'byDay', coalesce((select json_agg(json_build_object('day', d.day, 'known', d.known, 'stale', d.stale)
                                             order by d.day)
                             from (select to_char(occurred_at at time zone 'UTC', 'YYYY-MM-DD') as day,
                                          count(distinct turn_id) filter (where source_state in ('current', 'stale'))::int as known,
                                          count(distinct turn_id) filter (where source_state = 'stale')::int as stale
                                   from r group by 1) d), '[]'::json))
        from r)`
    : sql`null::json`;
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
    select g.state, g.reason, g.level, g.n, s.sources_retrieved, s.sources_known,
           ${staleSources} as stale_sources, ${turnCounts} as turn_counts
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
      unknown: toUnknown(unknown),
      knownByLevel,
      sources: {
        known: first?.sources_known ?? 0,
        retrieved: first?.sources_retrieved ?? 0,
      },
    },
    staleSources:
      options.staleSources === undefined
        ? null
        : staleSourcesJson.parse(first?.stale_sources),
    turnCounts: options.turnCounts
      ? turnCountsJson.parse(first?.turn_counts)
      : null,
  };
}
