/**
 * Environment signals S1-S6 (M06 T7), derived from the canonical rows, that is, from the result of
 * `dedup` and not from raw adapter candidates (a CHAIN candidate that loses must not count).
 *
 * Incremental and exact. A trace adds one `signal_contribution` row per signal it supports or
 * could support. After a batch only the touched traces are recomputed from their canonical rows;
 * the contribution rows are replaced and `environment_signal` is updated by the difference: counts
 * (`coverage_num`, `coverage_den`, `evidence_count`) by delta, times and seqs by an index lookup
 * on the contributions (min and max); the row is deleted when no trace supports the signal.
 * Cost: O(touched traces + log n), never the size of the environment. `referenceSignals`
 * recomputes the same values straight from the canonical rows of the whole environment, to check.
 *
 * What supports each signal (time = start of the turn that owns the row, event time; a turn with
 * no time adds none to `first_seen` / `last_seen`):
 * - S1 turn: every turn. No coverage.
 * - S2 identity: turns whose trace names a conversation (`session.id`, `gen_ai.conversation.id`)
 *   or a principal (`user.id`). Coverage: such turns / turns.
 * - S3 tools: tool calls: kind `tool`, or kind `retrieval` with a name of its own (a native or MCP
 *   tool that returns items; `isToolCall` in `analytics/slice.ts`). No coverage.
 * - S4 retrieval with ids: context items with `score`, or of kind `record` (a record read has an
 *   id of its own: `<source>/<id>`). Coverage: tool calls with a scored or record item /
 *   tool calls that have at least one context item or are of kind retrieval or rerank.
 * - S5 item metadata: context items with a non-empty `declared_c1` (the ledger keeps only C1 keys
 *   in metadata). Coverage: such items / items.
 * - S6 content hash: context items with a `content_hash` (`item_hashes`, or the hash the ingest derived from the document text). Coverage: such items / items.
 *
 * `first_seq`, `last_seq` and `evidence_count` summarize the evidence of the supporting rows (min,
 * max, distinct seqs; a seq belongs to one trace, so counts add up). No `evidence_link` rows:
 * provenance is the contributions per trace.
 */
import { sql, type SQL } from "drizzle-orm";
import { DERIVED_SIGNALS } from "../../shared/capabilities";
import type { LedgerContext } from "../ledger";
import { RETRIEVAL_SPAN } from "../semconv/generated";
import type { TenantTx } from "../utils/tenant";

const ADAPTER = "normalize";
const ADAPTER_VERSION = "2";
/** Traces per statement (one parameter each). */
const TRACE_CHUNK = 5000;

export type Signal = (typeof DERIVED_SIGNALS)[number];

/** How the sums of one signal change in a batch. */
interface Counts {
  num: number;
  den: number;
  evidence: number;
}

/** Row of `environment_signal` for S1-S6 as the reference computes it. */
export interface SignalValues {
  signal: Signal;
  firstSeen: string | null;
  lastSeen: string | null;
  coverageNum: number | null;
  coverageDen: number | null;
  firstSeq: number;
  lastSeq: number;
  evidenceCount: number;
}

function chainWhere(a: string, chain: LedgerContext): SQL {
  const col = (name: string) => sql.raw(`${a}.${name}`);
  return sql`${col("tenant_id")} = ${chain.tenantId} and ${col("project_id")} = ${chain.projectId}
    and ${col("environment_id")} = ${chain.environmentId}`;
}

const idList = (ids: readonly string[]) =>
  sql.join(
    ids.map((id) => sql`${id}`),
    sql`, `,
  );

/**
 * CTEs over the canonical rows of `traces` (all the environment when null): `sup` (one row per
 * supporting row: signal, trace, time, evidence) and `cov` (units with the signal and units that
 * could have it, per signal and trace). Joins on the indexed keys only: no correlated subquery.
 */
function supportCtes(chain: LedgerContext, traces: readonly string[] | null) {
  const only =
    traces === null ? sql`` : sql`and x.trace_id in (${idList(traces)})`;
  return sql`
    t as (
      select id, trace_id, conversation_id, principal_id, evidence_ids,
        coalesce(started_at, ended_at) as ts
      from turn x where ${chainWhere("x", chain)} ${only}),
    tc as (
      select c.id, t.trace_id, t.ts, c.kind, c.tool_name, c.evidence_ids
      from tool_call c join t on t.id = c.turn_id where ${chainWhere("c", chain)}),
    ci as (
      select i.tool_call_id, tc.trace_id, tc.ts, i.score, i.kind, i.evidence_ids,
        (i.score is not null or i.kind = 'record') as has_id,
        (i.declared_c1 is not null and i.declared_c1 <> '{}'::jsonb) as has_c1,
        (i.content_hash is not null) as has_hash
      from context_item i join tc on tc.id = i.tool_call_id where ${chainWhere("i", chain)}),
    calls as (
      select tc.id, tc.trace_id, tc.kind, count(ci.tool_call_id) as n_items,
        count(*) filter (where ci.has_id) as n_scored
      from tc left join ci on ci.tool_call_id = tc.id
      group by tc.id, tc.trace_id, tc.kind),
    sup as (
      select 'S1'::text as sig, trace_id, ts, evidence_ids as ev from t
      union all select 'S2', trace_id, ts, evidence_ids from t
        where conversation_id is not null or principal_id is not null
      union all select 'S3', trace_id, ts, evidence_ids from tc
        where coalesce(kind, 'tool') = 'tool' or (kind = 'retrieval' and tool_name <> ${RETRIEVAL_SPAN})
      union all select 'S4', trace_id, ts, evidence_ids from ci where has_id
      union all select 'S5', trace_id, ts, evidence_ids from ci where has_c1
      union all select 'S6', trace_id, ts, evidence_ids from ci where has_hash),
    cov as (
      select 'S2'::text as sig, trace_id,
        (count(*) filter (where conversation_id is not null or principal_id is not null))::bigint as num,
        count(*)::bigint as den from t group by trace_id
      union all select 'S4', trace_id, (count(*) filter (where n_scored > 0))::bigint,
        count(*)::bigint from calls
        where kind in ('retrieval', 'rerank') or n_items > 0 group by trace_id
      union all select 'S5', trace_id, (count(*) filter (where has_c1))::bigint,
        count(*)::bigint from ci group by trace_id
      union all select 'S6', trace_id, (count(*) filter (where has_hash))::bigint,
        count(*)::bigint from ci group by trace_id)`;
}

/** The contribution rows of the traces: `signal, trace_id, n_support, cov_*, times, seqs`. */
function contributionsSql(chain: LedgerContext, traces: readonly string[]) {
  return sql`
    ${supportCtes(chain, traces)},
    rows_agg as (
      select sig, trace_id, count(*) as n, min(ts) as first_seen, max(ts) as last_seen
      from sup group by sig, trace_id),
    seq_agg as (
      select sig, trace_id, min(s) as first_seq, max(s) as last_seq, count(distinct s) as n
      from sup cross join lateral unnest(sup.ev) as s group by sig, trace_id),
    contrib as (
      select coalesce(a.sig, c.sig) as signal, coalesce(a.trace_id, c.trace_id) as trace_id,
        coalesce(a.n, 0) as n_support, coalesce(c.num, 0) as cov_num, coalesce(c.den, 0) as cov_den,
        a.first_seen, a.last_seen, q.first_seq, q.last_seq, coalesce(q.n, 0) as evidence_count
      from rows_agg a
        full join cov c on c.sig = a.sig and c.trace_id = a.trace_id
        left join seq_agg q on q.sig = a.sig and q.trace_id = a.trace_id)`;
}

/**
 * Replaces the contributions of `traces` and returns, per signal, how the sums changed. One
 * statement: the data-modifying CTEs run once each, over the touched traces only.
 */
async function replaceContributions(
  tx: TenantTx,
  chain: LedgerContext,
  traces: readonly string[],
): Promise<Map<Signal, Counts>> {
  const scope = (a: string) => chainWhere(a, chain);
  // The key starts with the signal: probe it per signal, a trace-only filter would scan the table.
  const signalValues = sql.join(
    DERIVED_SIGNALS.map((signal) => sql`(${signal}::text)`),
    sql`, `,
  );
  const rows = await tx.execute<{
    signal: Signal;
    num: string;
    den: string;
    evidence: string;
  }>(sql`
    with ${contributionsSql(chain, traces)},
    new as (select * from contrib where n_support > 0 or cov_den > 0),
    old as (
      select sc.signal, sc.trace_id, sc.cov_num, sc.cov_den, sc.evidence_count
      from (values ${signalValues}) sg(signal)
        join signal_contribution sc on sc.signal = sg.signal
          and ${scope("sc")} and sc.trace_id in (${idList(traces)})),
    gone as (
      delete from signal_contribution sc using old
      where ${scope("sc")} and sc.signal = old.signal and sc.trace_id = old.trace_id
        and not exists (
          select 1 from new where new.signal = old.signal and new.trace_id = old.trace_id)
      returning 1),
    written as (
      insert into signal_contribution (
        tenant_id, project_id, environment_id, signal, trace_id, n_support, cov_num, cov_den,
        first_seen, last_seen, first_seq, last_seq, evidence_count)
      select ${chain.tenantId}, ${chain.projectId}, ${chain.environmentId}, signal, trace_id,
        n_support, cov_num, cov_den, first_seen, last_seen, first_seq, last_seq, evidence_count
      from new
      on conflict (tenant_id, project_id, environment_id, signal, trace_id) do update set
        n_support = excluded.n_support, cov_num = excluded.cov_num, cov_den = excluded.cov_den,
        first_seen = excluded.first_seen, last_seen = excluded.last_seen,
        first_seq = excluded.first_seq, last_seq = excluded.last_seq,
        evidence_count = excluded.evidence_count
      where (signal_contribution.n_support, signal_contribution.cov_num,
          signal_contribution.cov_den, signal_contribution.first_seen,
          signal_contribution.last_seen, signal_contribution.first_seq,
          signal_contribution.last_seq, signal_contribution.evidence_count)
        is distinct from (excluded.n_support, excluded.cov_num, excluded.cov_den,
          excluded.first_seen, excluded.last_seen, excluded.first_seq, excluded.last_seq,
          excluded.evidence_count)
      returning 1)
    select signal, sum(cov_num)::text as num, sum(cov_den)::text as den,
      sum(evidence_count)::text as evidence
    from (
      select signal, cov_num, cov_den, evidence_count from new
      union all select signal, -cov_num, -cov_den, -evidence_count from old) d
    group by signal`);
  return new Map(
    rows.map((r) => [
      r.signal,
      { num: Number(r.num), den: Number(r.den), evidence: Number(r.evidence) },
    ]),
  );
}

/**
 * Brings `environment_signal` of the given signals in line with their contributions. A stored
 * row moves by the delta. A signal with no stored row (absent so far, which includes every time
 * it reappears after being absent) is summed from its contributions: its coverage counts
 * accumulated while nothing supported it. That sum is O(contributions of the signal) (~330 ms
 * at 200k turns), so it is paid on each reappearance, not once.
 */
async function applyDeltas(
  tx: TenantTx,
  chain: LedgerContext,
  deltas: ReadonlyMap<Signal, Counts>,
): Promise<void> {
  if (deltas.size === 0) return;
  // Stable order (the statement locks the signal rows in VALUES order): no deadlock between runs.
  const values = sql.join(
    [...deltas]
      .sort(([a], [b]) => a.localeCompare(b))
      .map(
        ([signal, d]) =>
          sql`(${signal}::text, ${d.num}::bigint, ${d.den}::bigint, ${d.evidence}::bigint)`,
      ),
    sql`, `,
  );
  const mine = sql`${chainWhere("s", chain)} and s.signal = d.signal`;
  const sumOf = (column: string) =>
    sql`(select coalesce(sum(s.${sql.raw(column)}), 0) from signal_contribution s where ${mine})`;
  const edge = (column: string, desc: boolean, where: SQL) =>
    sql`(select s.${sql.raw(column)} from signal_contribution s where ${mine} and ${where}
      order by s.${sql.raw(column)} ${sql.raw(desc ? "desc" : "asc")} limit 1)`;
  await tx.execute(sql`
    with d(signal, d_num, d_den, d_ev) as (values ${values}),
    calc as (
      select d.signal,
        -- Ordered by the partial index: a bare EXISTS may scan the many rows with no support.
        (select 1 from signal_contribution s where ${mine} and s.n_support > 0
          order by s.first_seq limit 1) is not null as present,
        ${edge("first_seen", false, sql`s.first_seen is not null`)} as first_seen,
        ${edge("last_seen", true, sql`s.last_seen is not null`)} as last_seen,
        ${edge("first_seq", false, sql`s.n_support > 0 and s.first_seq is not null`)} as first_seq,
        ${edge("last_seq", true, sql`s.n_support > 0 and s.last_seq is not null`)} as last_seq,
        case when es.id is null then ${sumOf("cov_num")}
          else coalesce(es.coverage_num, 0) + d.d_num end as num,
        case when es.id is null then ${sumOf("cov_den")}
          else coalesce(es.coverage_den, 0) + d.d_den end as den,
        case when es.id is null then ${sumOf("evidence_count")}
          else es.evidence_count + d.d_ev end as ev
      from d left join environment_signal es
        on es.tenant_id = ${chain.tenantId} and es.project_id = ${chain.projectId}
        and es.environment_id = ${chain.environmentId} and es.signal = d.signal::signal_kind)
    insert into environment_signal (
      tenant_id, project_id, environment_id, signal, first_seen, last_seen,
      coverage_num, coverage_den, confidence, method, adapter, adapter_version,
      first_seq, last_seq, evidence_count)
    select ${chain.tenantId}, ${chain.projectId}, ${chain.environmentId}, signal::signal_kind,
      first_seen, last_seen, case when den > 0 then num end, case when den > 0 then den end,
      'observed'::confidence, 'canonical', ${ADAPTER}, ${ADAPTER_VERSION},
      coalesce(first_seq, 0), coalesce(last_seq, 0), ev
    from calc where present
    on conflict (tenant_id, project_id, environment_id, signal) do update set
      first_seen = excluded.first_seen, last_seen = excluded.last_seen,
      coverage_num = excluded.coverage_num, coverage_den = excluded.coverage_den,
      confidence = excluded.confidence, method = excluded.method, adapter = excluded.adapter,
      adapter_version = excluded.adapter_version,
      first_seq = excluded.first_seq, last_seq = excluded.last_seq,
      evidence_count = excluded.evidence_count
    where (environment_signal.first_seen, environment_signal.last_seen,
        environment_signal.coverage_num, environment_signal.coverage_den,
        environment_signal.confidence, environment_signal.method, environment_signal.adapter,
        environment_signal.adapter_version, environment_signal.first_seq,
        environment_signal.last_seq, environment_signal.evidence_count)
      is distinct from (excluded.first_seen, excluded.last_seen, excluded.coverage_num,
        excluded.coverage_den, excluded.confidence, excluded.method, excluded.adapter,
        excluded.adapter_version, excluded.first_seq, excluded.last_seq,
        excluded.evidence_count)`);
  await tx.execute(sql`
    with d(signal) as (values ${sql.join(
      [...deltas.keys()].map((signal) => sql`(${signal}::text)`),
      sql`, `,
    )})
    delete from environment_signal es using d
    where ${chainWhere("es", chain)} and es.signal = d.signal::signal_kind
      and (
        select 1 from signal_contribution s
        where ${chainWhere("s", chain)} and s.signal = d.signal and s.n_support > 0
        order by s.first_seq limit 1) is null`);
}

/**
 * Updates S1-S6 after the canonical rows of `traceIds` were written (also the traces that now
 * yield nothing: their contributions go away). Exactness depends on one writer per environment
 * at a time: the normalizer holds the chain's `normalize_cursor` row lock. As a guard for any
 * other caller the function takes a transaction advisory lock on the environment (re-entrant
 * for the same session, released at commit), so two runs cannot interleave their deltas.
 */
export async function deriveSignals(
  tx: TenantTx,
  chain: LedgerContext,
  traceIds: readonly string[],
): Promise<void> {
  // The statements cost a few index probes; their estimated cost is inflated by the sums that run
  // only for a signal with no row, which would trigger JIT compilation (~400 ms) on every batch.
  await tx.execute(sql`set local jit = off`);
  const lockKey = [
    "signals",
    chain.tenantId,
    chain.projectId,
    chain.environmentId,
  ].join("/");
  await tx.execute(sql`select pg_advisory_xact_lock(hashtext(${lockKey}))`);
  const total = new Map<Signal, Counts>();
  for (let i = 0; i < traceIds.length; i += TRACE_CHUNK) {
    const part = await replaceContributions(
      tx,
      chain,
      traceIds.slice(i, i + TRACE_CHUNK),
    );
    for (const [signal, d] of part) {
      const sum = total.get(signal) ?? { num: 0, den: 0, evidence: 0 };
      total.set(signal, {
        num: sum.num + d.num,
        den: sum.den + d.den,
        evidence: sum.evidence + d.evidence,
      });
    }
  }
  await applyDeltas(tx, chain, total);
}

/**
 * Reference: S1-S6 of the whole environment computed straight from its canonical rows, with no
 * contribution rows and no deltas. O(environment); for verification (`normalize:verify-signals`),
 * not for the hot path.
 */
export async function referenceSignals(
  tx: TenantTx,
  chain: LedgerContext,
): Promise<SignalValues[]> {
  const rows = await tx.execute<{
    signal: Signal;
    first_seen: Date | null;
    last_seen: Date | null;
    num: string | null;
    den: string | null;
    first_seq: string;
    last_seq: string;
    evidence_count: string;
  }>(sql`
    with ${supportCtes(chain, null)},
    agg as (
      select sig, min(ts) as first_seen, max(ts) as last_seen, min(s) as first_seq,
        max(s) as last_seq, count(distinct s) as n
      from sup cross join lateral unnest(sup.ev) as s group by sig),
    totals as (select sig, sum(num) as num, sum(den) as den from cov group by sig)
    select agg.sig as signal, agg.first_seen, agg.last_seen,
      (case when totals.den > 0 then totals.num end)::text as num,
      (case when totals.den > 0 then totals.den end)::text as den,
      agg.first_seq::text, agg.last_seq::text, agg.n::text as evidence_count
    from agg left join totals on totals.sig = agg.sig order by agg.sig`);
  return rows.map((r) => ({
    signal: r.signal,
    firstSeen:
      r.first_seen === null ? null : new Date(r.first_seen).toISOString(),
    lastSeen: r.last_seen === null ? null : new Date(r.last_seen).toISOString(),
    coverageNum: r.num === null ? null : Number(r.num),
    coverageDen: r.den === null ? null : Number(r.den),
    firstSeq: Number(r.first_seq),
    lastSeq: Number(r.last_seq),
    evidenceCount: Number(r.evidence_count),
  }));
}
