/**
 * Environment signals S1-S6 (M06 T7), derived from the canonical rows, that is, from the result of
 * `dedup` and not from raw adapter candidates (a CHAIN candidate that loses must not count). The
 * rows are a function of the current state of the environment, so an incremental run and a rebuild
 * give the same values whatever the batch boundaries. S7 is the exception: a usage span is not an
 * entity, so it is read from the span (see the ctxflow adapter) and merged like any aggregate.
 *
 * What supports each signal (time = start of the turn that owns the row, event time):
 * - S1 turn: every turn. No coverage.
 * - S2 identity: turns with a conversation key (`session.id` / `gen_ai.conversation.id`).
 *   Coverage: turns with identity / turns.
 * - S3 tools: tool calls of kind `tool`. No coverage.
 * - S4 retrieval with ids: context items with `item_ref` and `score`.
 *   Coverage: retrieval and rerank calls with at least one scored item / retrieval and rerank calls.
 * - S5 item metadata: context items with a non-empty `declared_c1`. Coverage: such items / items.
 * - S6 content hash: context items with a custody `content_hash`. Coverage: such items / items.
 *
 * `first_seq`, `last_seq` and `evidence_count` summarize the evidence of the supporting rows (min,
 * max, distinct seqs); `evidence_link` holds the list. The cost of a run is proportional to the
 * canonical rows of the environment, and it runs only when the batch touched a trace.
 */
import { sql, type SQL } from "drizzle-orm";
import type { LedgerContext } from "../ledger";
import type { TenantTx } from "../utils/tenant";

const ADAPTER = "normalize";
const ADAPTER_VERSION = "1";
const STATE_SIGNALS = sql`('S1', 'S2', 'S3', 'S4', 'S5', 'S6')`;

/** CTEs `sup` (one row per supporting canonical row: signal, time, evidence) and `cov`. */
function supportCtes(chain: LedgerContext): SQL {
  const at = (a: string) => {
    const col = (name: string) => sql.raw(`${a}.${name}`);
    return sql`${col("tenant_id")} = ${chain.tenantId} and ${col("project_id")} = ${chain.projectId}
      and ${col("environment_id")} = ${chain.environmentId}`;
  };
  return sql`
    t as (
      select id, conversation_id, evidence_ids,
        coalesce(started_at, ended_at, 'epoch'::timestamptz) as ts
      from turn x where ${at("x")}),
    tc as (
      select c.id, c.kind, t.ts, c.evidence_ids
      from tool_call c join t on t.id = c.turn_id where ${at("c")}),
    ci as (
      select i.tool_call_id, i.score, i.declared_c1, i.content_hash, tc.ts, i.evidence_ids
      from context_item i join tc on tc.id = i.tool_call_id where ${at("i")}),
    sup as (
      select 'S1'::signal_kind as sig, ts, evidence_ids as ev from t
      union all select 'S2', ts, evidence_ids from t where conversation_id is not null
      union all select 'S3', ts, evidence_ids from tc where coalesce(kind, 'tool') = 'tool'
      union all select 'S4', ts, evidence_ids from ci where score is not null
      union all select 'S5', ts, evidence_ids from ci
        where declared_c1 is not null and declared_c1 <> '{}'::jsonb
      union all select 'S6', ts, evidence_ids from ci where content_hash is not null),
    cov as (
      select 'S2'::signal_kind as sig,
        (count(*) filter (where conversation_id is not null))::bigint as num,
        count(*)::bigint as den from t
      union all select 'S4',
        (count(*) filter (where exists (
          select 1 from ci where ci.tool_call_id = tc.id and ci.score is not null)))::bigint,
        count(*)::bigint
        from tc where kind in ('retrieval', 'rerank')
      union all select 'S5',
        (count(*) filter (where declared_c1 is not null and declared_c1 <> '{}'::jsonb))::bigint,
        count(*)::bigint from ci
      union all select 'S6',
        (count(*) filter (where content_hash is not null))::bigint,
        count(*)::bigint from ci)`;
}

/** Recomputes the S1-S6 rows of the environment (and their evidence links) from its canonical rows. */
export async function deriveSignals(
  tx: TenantTx,
  chain: LedgerContext,
): Promise<void> {
  const ctes = supportCtes(chain);
  const here = sql`es.tenant_id = ${chain.tenantId} and es.project_id = ${chain.projectId}
    and es.environment_id = ${chain.environmentId}`;

  // Links of evidence that no longer supports the signal (a turn changed or vanished).
  await tx.execute(sql`
    with ${ctes}
    delete from evidence_link l using environment_signal es
    where ${here} and es.signal in ${STATE_SIGNALS}
      and l.tenant_id = es.tenant_id and l.project_id = es.project_id
      and l.environment_id = es.environment_id
      and l.entity_kind = 'environment_signal' and l.entity_id = es.id
      and not exists (
        select 1 from sup cross join lateral unnest(sup.ev) as s
        where sup.sig = es.signal and s = l.seq)`);
  // Signals that have no supporting row any more.
  await tx.execute(sql`
    with ${ctes}
    delete from environment_signal es
    where ${here} and es.signal in ${STATE_SIGNALS}
      and not exists (select 1 from sup where sup.sig = es.signal)`);
  await tx.execute(sql`
    with ${ctes},
    agg as (
      select sup.sig, min(ts) as first_seen, max(ts) as last_seen,
        min(s) as first_seq, max(s) as last_seq, count(distinct s) as n
      from sup cross join lateral unnest(sup.ev) as s group by sup.sig)
    insert into environment_signal (
      tenant_id, project_id, environment_id, signal, first_seen, last_seen,
      coverage_num, coverage_den, confidence, method, adapter, adapter_version,
      first_seq, last_seq, evidence_count)
    select ${chain.tenantId}, ${chain.projectId}, ${chain.environmentId}, agg.sig,
      agg.first_seen, agg.last_seen, cov.num, cov.den,
      'observed'::confidence, 'canonical', ${ADAPTER}, ${ADAPTER_VERSION},
      agg.first_seq, agg.last_seq, agg.n
    from agg left join cov on cov.sig = agg.sig
    on conflict (tenant_id, project_id, environment_id, signal) do update set
      first_seen = excluded.first_seen, last_seen = excluded.last_seen,
      coverage_num = excluded.coverage_num, coverage_den = excluded.coverage_den,
      first_seq = excluded.first_seq, last_seq = excluded.last_seq,
      evidence_count = excluded.evidence_count
    where (environment_signal.first_seen, environment_signal.last_seen,
        environment_signal.coverage_num, environment_signal.coverage_den,
        environment_signal.first_seq, environment_signal.last_seq,
        environment_signal.evidence_count)
      is distinct from (excluded.first_seen, excluded.last_seen,
        excluded.coverage_num, excluded.coverage_den,
        excluded.first_seq, excluded.last_seq, excluded.evidence_count)`);
  await tx.execute(sql`
    with ${ctes}
    insert into evidence_link (tenant_id, project_id, environment_id, entity_kind, entity_id, seq)
    select distinct es.tenant_id, es.project_id, es.environment_id, 'environment_signal'::entity_kind,
      es.id, s
    from sup cross join lateral unnest(sup.ev) as s
    join environment_signal es on es.signal = sup.sig
    where ${here}
    on conflict do nothing`);
}
