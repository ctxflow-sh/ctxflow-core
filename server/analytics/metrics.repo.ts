/**
 * Environment analytics: M3, M4 and M5 of an environment, as numerator and denominator, from
 * `span` and its child tables (SQL over the window turn set of `turn-sql.repo.ts`; C6 from
 * `lineage.ts`). A metric whose signals (S1-S11, computed at read time by `signals.ts`) are
 * missing is `unavailable`, never 0. Pure function of the database: no state, the caller opens
 * the tenant transaction (`withTenant`, with the project).
 */
import { sql, type SQL } from "drizzle-orm";
import { z } from "zod";
import {
  METRIC_CATALOG,
  METRIC_IDS,
  missingSignalsReason,
  missingSignalsUnlockedBy,
  NO_RETRIEVAL_REASON,
  type EnvironmentMetrics,
  type MetricId,
  type MetricResult,
  type MetricsQuery,
  type Unavailable,
} from "#shared/metrics";
import { c6Unavailable } from "#shared/lineage";
import { SIGNAL_CATALOG, type SignalId } from "#shared/capabilities";
import type { SignalSeen } from "#shared/signal-capabilities";
import {
  activityOf,
  activityPredicate,
  chainFilter,
} from "../trace/trace.repo";
import { callKeySql, callTwinsSql, isToolRowSql } from "./call-pairing.repo";
import { c6Aggregate, type C6Aggregate } from "./lineage.repo";
import {
  probeArms,
  signalsOf,
  signalTimes,
  type SignalArms,
} from "./signals.repo";
import {
  agentContainsSql,
  stepParentSql,
  agentTurnSpan,
  inTracesWhere,
  queryable,
} from "./slice.repo";
import { agentFilter, withoutNestedLoops } from "./turn-sql.repo";
import type { LedgerContext } from "../ledger";
import { MemoKey } from "../utils/tx-memo";
import { dbOf, type Tx, type TenantTx } from "../utils/tenant";

interface Sum {
  numerator: number;
  denominator: number;
}

/** Row of the one statement that sums M3, M4 and M5. */
const sumsRow = z.object({
  m3_n: z.coerce.number(),
  m3_d: z.coerce.number(),
  m4_n: z.coerce.number(),
  m4_d: z.coerce.number(),
  m5_n: z.coerce.number(),
  m5_d: z.coerce.number(),
});

/** The CTEs of trace ids that the agent and tool spans already answer. */
type FlagCte = "conv_flagged" | "user_flagged";

/**
 * The traces that have a latest activity span in the window with a non-null `column`
 * (`conversation_key` or `end_user_ref`) and that `flagged` (a CTE of trace ids already answered
 * by the agent and tool spans) does not list: what the LLM spans add. It starts from the rows that
 * carry the column, so a trace with none costs nothing, and judges "latest" by one probe of
 * `span_identity_idx` only for the rows of traces not yet answered.
 */
function extraTraces(
  column: "conversation_key" | "end_user_ref",
  flagged: FlagCte,
  chain: LedgerContext,
  query: Pick<MetricsQuery, "from" | "to">,
): SQL {
  return sql`select distinct f.trace_id from span f
    where ${chainFilter("f", chain)} and f.received_at >= ${query.from}::timestamptz
      and f.received_at < ${query.to}::timestamptz and ${sql.raw(`f.${column}`)} is not null
      and ${activityOf("f")}
      and f.trace_id in (select t.trace_id from trace_flags t)
      and f.trace_id not in (select x.trace_id from ${sql.raw(flagged)} x)
      and f.seq >= (select max(l.seq) from span l where ${chainFilter("l", chain)}
        and l.trace_id = f.trace_id and l.span_id = f.span_id
        and l.received_at >= ${query.from}::timestamptz and l.received_at < ${query.to}::timestamptz
        and ${activityPredicate})`;
}

/**
 * The columns of a call row (`calls0`), from the activity row `a` and its turn `t`.
 */
const IS_TOOL = isToolRowSql(
  sql`coalesce(a.tool_kind, 'tool')`,
  sql`a.tool_name`,
);
const CALL_COLUMNS = sql`a.id, a.trace_id, a.span_id, a.parent_span_id, a.started_at, a.ended_at as ended_at,
         coalesce(a.tool_kind, 'tool') as kind, coalesce(a.tool_name, 'unknown') as name,
         coalesce(a.tool_side, 'client') as side, coalesce(a.tool_remote, false) as remote, a.pair_id,
         t.turn_span, t.agent,
         ${IS_TOOL} as is_tool`;

/**
 * Sums of M3, M4 and M5 over the turns of the slice, from `span` (see `windowTurnCtes` for the
 * turn definition and its bounded differences). M3 counts retrieval calls (a client and
 * server pair once) with an identified item; M4 counts server-seen tool calls whose turn names a
 * conversation and a user on its activity spans; M5 counts agent turns with no remote client call
 * lacking a server twin and no unverifiable item.
 *
 * Same turns and calls as `windowTurnCtes`, each part reading only what it needs. `act` is the
 * agent and tool spans of the window, latest version each. Bounded difference: a span whose latest
 * version drops its agent and tool attributes keeps its earlier version (the original dropped it).
 * M4 takes conversation and user from `act`, and from the trace's other activity spans only when
 * `act` says nothing.
 */
async function sums(
  tx: Tx,
  chain: LedgerContext,
  query: MetricsQuery,
): Promise<Map<string, Sum>> {
  const result = new Map<string, Sum>();
  const agent = query.agent;
  const candidate =
    agent === undefined
      ? sql``
      : sql` and ${inTracesWhere(chain, query, sql.raw("s.trace_id"), (m) => agentTurnSpan(m, agent))}`;
  const extraConv = extraTraces(
    "conversation_key",
    "conv_flagged",
    chain,
    query,
  );
  const extraUser = extraTraces("end_user_ref", "user_flagged", chain, query);
  const rows = await withoutNestedLoops(tx, () =>
    dbOf(tx).execute(sql`
    with act as materialized (
      select distinct on (s.trace_id, s.span_id)
             s.id, s.trace_id, s.span_id, s.parent_span_id, s.started_at, s.turn_kind, s.tool_name,
             s.tool_kind, s.agent_name, s.agent_key, s.ended_at, s.tool_side, s.tool_remote, s.pair_id,
             s.conversation_key, s.end_user_ref
      from span s
      where ${chainFilter("s", chain)}
        and s.received_at >= ${query.from}::timestamptz and s.received_at < ${query.to}::timestamptz${candidate}
        and ${activityOf("s")}
        and (s.turn_kind = 'agent' or s.tool_name is not null or s.tool_kind is not null)
      order by s.trace_id, s.span_id, s.seq desc),
    agent_turn as (
      select a.trace_id, a.span_id as turn_span, a.started_at, coalesce(a.agent_name, a.agent_key) as agent
      from act a
      left join act p on p.trace_id = a.trace_id and p.span_id = a.parent_span_id
      where a.turn_kind = 'agent' and p.span_id is null
        and not exists (select 1 from act c where c.trace_id = a.trace_id and c.turn_kind = 'agent' and ${agentContainsSql("c", "a")}
      and not ${stepParentSql("a", sql`${chain.tenantId}`, sql`${chain.projectId}`, sql`${chain.environmentId}`)})),
    turns as materialized (
      select x.*, count(*) over (partition by x.trace_id) as n from (
        select t.trace_id, t.turn_span, t.started_at, t.agent from agent_turn t
        union all
        select a.trace_id, null::text, min(a.started_at), null::text
        from act a group by a.trace_id
        having not exists (select 1 from agent_turn t where t.trace_id = a.trace_id)) x),
    -- A call goes to the turn that started last before it (else the latest turn). A trace with one
    -- turn needs no choice, so only the traces with several turns sort.
    calls0 as (
      select ${CALL_COLUMNS}
      from act a join turns t on t.trace_id = a.trace_id
      where (a.tool_name is not null or a.tool_kind is not null) and t.n = 1
      union all
      (select distinct on (a.id) ${CALL_COLUMNS}
      from act a join turns t on t.trace_id = a.trace_id
      where (a.tool_name is not null or a.tool_kind is not null) and t.n > 1
      order by a.id, (t.turn_span is not null and t.started_at <= a.started_at) desc, t.started_at desc nulls last)),
    ${callTwinsSql("pair_twin", "calls0", { parentSpanId: "parent_span_id", name: "name", side: "side", pairId: "pair_id", startedAt: "started_at", endedAt: "ended_at" })},
    calls as materialized (
      select c.id, c.trace_id, c.turn_span, coalesce(c.turn_span, '') as tk, c.agent, c.kind, c.side, c.remote, c.is_tool,
             ${callKeySql("c", "w", "'call:'")} as lkey
      from calls0 c left join pair_twin w on w.trace_id = c.trace_id and w.span_id = c.span_id),
    glob as materialized (
      select c.trace_id, c.tk, c.lkey, c.agent, bool_or(c.side = 'server') as has_server,
             bool_or(c.kind = 'retrieval') as in_retrieval, bool_or(c.is_tool) as has_tool
      from calls c group by c.trace_id, c.tk, c.lkey, c.agent),
    -- What the agent and tool spans already say about the conversation and the user of a trace.
    trace_flags as materialized (
      select a.trace_id, bool_or(a.conversation_key is not null) as has_conv, bool_or(a.end_user_ref is not null) as has_user
      from act a group by a.trace_id),
    conv_flagged as materialized (select f.trace_id from trace_flags f where f.has_conv),
    user_flagged as materialized (select f.trace_id from trace_flags f where f.has_user),
    conv_extra as materialized (${extraConv}),
    user_extra as materialized (${extraUser}),
    m3 as (
      select count(*) as d,
             (select count(*) from (
                select distinct c.trace_id, c.tk, c.lkey
                from calls c join glob g on g.trace_id = c.trace_id and g.tk = c.tk and g.lkey = c.lkey
                where g.in_retrieval${agentFilter("g", query)}
                  and (select 1 from span_document d where d.span_id = c.id and d.identified limit 1) is not null) y) as n
      from glob g where g.in_retrieval${agentFilter("g", query)}),
    m4 as (
      select count(*) as d,
             count(*) filter (where (f.has_conv or g.trace_id in (select e.trace_id from conv_extra e))
                                and (f.has_user or g.trace_id in (select e.trace_id from user_extra e))) as n
      from glob g join trace_flags f on f.trace_id = g.trace_id
      where g.has_server and g.has_tool${agentFilter("g", query)}),
    -- Turns with an item that cannot be verified: found once from the calls, then joined.
    unverified as (
      select distinct c.trace_id, c.turn_span
      from calls c join span_document d on d.span_id = c.id
      where c.turn_span is not null and not d.verifiable),
    unlinked as (
      select distinct c.trace_id, c.turn_span
      from calls c join glob g on g.trace_id = c.trace_id and g.tk = c.tk and g.lkey = c.lkey
      where c.turn_span is not null and c.side = 'client' and c.remote and not g.has_server),
    m5 as (
      select (l.trace_id is null and u.trace_id is null) as ok
      from agent_turn t
      left join unlinked l on l.trace_id = t.trace_id and l.turn_span = t.turn_span
      left join unverified u on u.trace_id = t.trace_id and u.turn_span = t.turn_span
      where true${agentFilter("t", query)})
    select (select n from m3) as m3_n, (select d from m3) as m3_d,
           (select n from m4) as m4_n, (select d from m4) as m4_d,
           (select count(*) filter (where ok) from m5) as m5_n, (select count(*) from m5) as m5_d`),
  );
  const row = sumsRow.parse(rows[0]);
  result.set("M3", { numerator: row.m3_n, denominator: row.m3_d });
  result.set("M4", { numerator: row.m4_n, denominator: row.m4_d });
  result.set("M5", { numerator: row.m5_n, denominator: row.m5_d });
  return result;
}

/** The result of a metric that cannot be computed: no figures, never 0. */
function unavailableResult(
  base: Pick<MetricResult, "id" | "label" | "unit" | "definition">,
  why: Unavailable,
  coverage: MetricResult["coverage"] = null,
): MetricResult {
  return {
    ...base,
    status: "unavailable",
    numerator: null,
    denominator: null,
    ratio: null,
    reason: why.reason,
    unlockedBy: why.unlockedBy,
    coverage,
  };
}

/**
 * C6: stale items over the items whose source state is known. `partial` when some items are
 * unknown or ambiguous (they are in `coverage`, never in the figures); `unavailable` when none is
 * known.
 */
async function c6Result(
  tx: Tx,
  chain: LedgerContext,
  query: MetricsQuery,
  base: Pick<MetricResult, "id" | "label" | "unit" | "definition">,
  given?: C6Aggregate,
): Promise<MetricResult> {
  const { stale, current, coverage } =
    given ?? (await c6Aggregate(tx, chain, query));
  const why = c6Unavailable(coverage);
  if (why !== null) return unavailableResult(base, why, coverage);
  const denominator = stale + current;
  const left = coverage.total - coverage.known;
  const top = coverage.unknown[0];
  return {
    ...base,
    status: left === 0 && !coverage.truncated ? "available" : "partial",
    numerator: stale,
    denominator,
    ratio: stale / denominator,
    reason:
      [
        left === 0
          ? null
          : `The source state is known for ${coverage.known} of ${coverage.total} items (${coverage.unknown.reduce((n, u) => n + u.count, 0)} unknown, ${coverage.ambiguous} ambiguous)`,
        coverage.truncated
          ? `The range holds more retrieved items than the stale-context check evaluates: only the newest ${coverage.total} are counted`
          : null,
      ]
        .filter((x) => x !== null)
        .join(". ") || null,
    unlockedBy: top?.unlockedBy ?? null,
    coverage,
  };
}

/**
 * M3, M4, M5 and C6 of the environment `chain`, filtered by the
 * event time of the turn (`from` inclusive, `to` exclusive) and by agent. Reads in one snapshot
 * when the caller's transaction is a snapshot.
 */
export async function environmentMetrics(
  tx: Tx,
  chain: LedgerContext,
  query: MetricsQuery,
  /** C6 of the same slice when the caller already has it (it is not read again). */
  c6?: C6Aggregate,
  /** The metrics to compute (all by default): the sums of M3-M5 are read only when one of them is asked for. */
  only: readonly MetricId[] = METRIC_IDS,
): Promise<EnvironmentMetrics> {
  const present = await presentSignals(tx, chain);
  const hasRetrieval = await anyRetrievalCall(tx, chain);
  const totals = only.some((id) => id !== "C6")
    ? await sums(tx, chain, query)
    : new Map<string, Sum>();
  const metrics: MetricResult[] = [];
  for (const id of METRIC_IDS.filter((m) => only.includes(m))) {
    const spec = METRIC_CATALOG[id];
    const base = {
      id,
      label: spec.label,
      unit: spec.unit,
      definition: spec.definition,
    };
    const why = unavailableWhy(spec, present, hasRetrieval);
    if (why !== null) {
      metrics.push(unavailableResult(base, why));
      continue;
    }
    if (id === "C6") {
      metrics.push(await c6Result(tx, chain, query, base, c6));
      continue;
    }
    const { numerator, denominator } = totals.get(id) ?? {
      numerator: 0,
      denominator: 0,
    };
    if (numerator > denominator) {
      throw new Error(
        `metric ${id}: numerator ${numerator} above denominator ${denominator}`,
      );
    }
    metrics.push({
      ...base,
      status: "available",
      numerator,
      denominator,
      ratio: denominator === 0 ? null : numerator / denominator,
      reason:
        denominator === 0
          ? (spec.emptyReason ?? "Nothing to count for these filters")
          : null,
      unlockedBy: null,
      coverage: null,
    });
  }
  return {
    environmentId: chain.environmentId,
    range: { from: query.from, to: query.to },
    agentId: query.agent ?? null,
    metrics,
  };
}

const signalsMemo = new MemoKey<SignalArms>();
const retrievalMemo = new MemoKey<boolean>();

/** The signals (S1-S11) present in the environment, read once per transaction. */
export async function presentSignals(
  tx: Tx,
  chain: LedgerContext,
): Promise<Set<SignalId>> {
  return new Set(signalsOf(await signalArms(tx, chain)));
}

/** The probes of each signal that hold, read once per transaction like {@link presentSignals}. */
const signalArms = (
  tx: Tx | TenantTx,
  chain: LedgerContext,
): Promise<SignalArms> =>
  signalsMemo.run(queryable(tx), chain.environmentId, () =>
    probeArms(tx, chain),
  );

/**
 * Every present signal of the environment `chain` with its first and last time seen, the input of
 * `buildCapabilities`. Coverage is null: a ratio over the environment is an aggregate, not a probe.
 */
export async function signalRows(
  tx: Tx | TenantTx,
  chain: LedgerContext,
): Promise<SignalSeen[]> {
  const times = await signalTimes(tx, chain, await signalArms(tx, chain));
  return times.map((t) => ({ ...t, num: null, den: null }));
}

/** True when the environment has at least one retrieval call (any time, any agent): a probe of index I1. */
export function anyRetrievalCall(
  tx: Tx | TenantTx,
  chain: LedgerContext,
): Promise<boolean> {
  return retrievalMemo.run(queryable(tx), chain.environmentId, async () => {
    const rows = await queryable(tx).execute(sql`
      select 1 from span where tenant_id = ${chain.tenantId} and project_id = ${chain.projectId}
        and environment_id = ${chain.environmentId} and tool_kind = 'retrieval' limit 1`);
    return rows.length > 0;
  });
}

/**
 * Why a metric or omission kind is unavailable and what unlocks it: missing signals first, else no
 * retrieval call when it needs one; null when it is available.
 */
export function unavailableWhy(
  spec: { requires: readonly SignalId[]; needsRetrieval?: true },
  present: ReadonlySet<SignalId>,
  hasRetrieval: boolean,
): Unavailable | null {
  const missing = spec.requires.filter((s) => !present.has(s));
  if (missing.length > 0) {
    return {
      reason: missingSignalsReason(missing),
      unlockedBy: missingSignalsUnlockedBy(missing),
    };
  }
  return spec.needsRetrieval === true && !hasRetrieval
    ? {
        reason: NO_RETRIEVAL_REASON,
        unlockedBy: SIGNAL_CATALOG.S4.unlockedBy,
      }
    : null;
}

/** The reason text of `unavailableWhy`; null when it is available. */
export function unavailableReason(
  spec: { requires: readonly SignalId[]; needsRetrieval?: true },
  present: ReadonlySet<SignalId>,
  hasRetrieval: boolean,
): string | null {
  return unavailableWhy(spec, present, hasRetrieval)?.reason ?? null;
}
