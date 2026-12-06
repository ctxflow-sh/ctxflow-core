/**
 * Deletes the derived rows of a set of traces (end-user erasure request, ADR-021): the rows the
 * normalizer built from those traces, and nothing else. Other traces of the environment keep their
 * rows, so the data of other users stays visible with no rebuild. Runs in the caller's transaction,
 * which holds the lock of the normalizer cursor of the chain (`lockChainCursor`).
 *
 * What goes: per-trace rows by their trace column (`artifact_edge`, `step`, `call_operation`,
 * `source_event`: `trace_ref`; `turn`: `trace_id`, with `tool_call` and `context_item` through the
 * cascade) and `index_event` by the `seq` of the spans (it has no trace
 * column); the `evidence_link` rows of those spans; the dead letters (`normalize_skipped`) of those
 * spans. Then what that leaves unused: pipelines with no step, artifact versions with no edge,
 * artifacts with no version.
 *
 * Aggregates (conversation, principal, agent, environment_signal): the ones the deleted links
 * pointed at are settled like the retention does (`settleAggregateBatch`): with links left they get
 * `first_seq`, `last_seq` and `evidence_count` from them; with no link and nothing referencing them
 * they are deleted (the user's principal and conversations); with no link that something still
 * references they stay. S1-S6 are re-derived by `deriveSignals`, which removes the contributions of the traces and subtracts their deltas (the contribution rows must still exist when it runs).
 * The other counters of a kept aggregate are not recomputed, as in the retention.
 *
 * A conversation has one `principal_id` (the user of the last trace the normalizer saw in it), so a
 * conversation shared with another user can still point at the erased user's principal. Before the
 * settle, each touched conversation whose principal has no turn left in it takes the principal of
 * the remaining turn with a user whose evidence is newest in the ledger, or null when none is left (`repointConversations`). This
 * also lets the erased principal be deleted. A cancel rebuilds the derived data from the ledger,
 * which brings the original label back.
 */
import { sql, type SQL } from "drizzle-orm";
import type { LedgerContext } from "../ledger";
import { deriveSignals } from "../normalize/signals";
import {
  LINKLESS_SIGNALS,
  chainSql,
  referencedBy,
  type AggregateKind,
} from "../retention/ledger";
import type { TenantTx } from "../utils/tenant";

/** Traces per statement: the lists stay small however many traces the user has. */
const TRACE_CHUNK = 500;

interface IdRow extends Record<string, unknown> {
  id: string | null;
}

/** Ids of one column of the rows a statement returned, without nulls. */
const idsOf = (rows: readonly IdRow[]): string[] =>
  rows.flatMap((r) => (r.id === null ? [] : [String(r.id)]));

/** The `seq` of the span events of `traces` (the chain-trace index). */
function seqsOf(chain: LedgerContext, traces: readonly string[]): SQL {
  return sql`(select v.seq from evidence_event v
    where ${chainSql("v", chain)} and v.kind = 'span' and v.trace_id = any(${sql.param(traces)}::text[]))`;
}

/** A SQL array literal of ids. */
const bigints = (ids: readonly string[]): SQL =>
  sql`${sql.param(ids)}::bigint[]`;

/** The sets the settle step needs after the per-trace rows are gone. */
interface Touched {
  pipelines: Set<string>;
  versions: Set<string>;
  aggregates: Map<AggregateKind, Set<string>>;
}

function touch(touched: Touched, kind: AggregateKind, id: string): void {
  const set = touched.aggregates.get(kind) ?? new Set<string>();
  set.add(id);
  touched.aggregates.set(kind, set);
}

/** Deletes the per-trace rows and the links of one chunk of traces, noting what to settle. */
async function deleteChunk(
  tx: TenantTx,
  chain: LedgerContext,
  traces: readonly string[],
  touched: Touched,
): Promise<void> {
  const inTraces = sql`= any(${sql.param(traces)}::text[])`;
  const edges = await tx.execute<{
    input_version_id: string | null;
    output_version_id: string | null;
  }>(sql`delete from artifact_edge a
    where ${chainSql("a", chain)} and a.trace_ref ${inTraces}
    returning a.input_version_id, a.output_version_id`);
  for (const e of edges) {
    for (const id of [e.input_version_id, e.output_version_id]) {
      if (id !== null) touched.versions.add(String(id));
    }
  }
  const steps = await tx.execute<{ id: string | null }>(sql`delete from step s
    where ${chainSql("s", chain)} and s.trace_ref ${inTraces}
    returning s.pipeline_id as id`);
  for (const id of idsOf(steps)) touched.pipelines.add(id);
  await tx.execute(sql`delete from call_operation c
    where ${chainSql("c", chain)} and c.trace_ref ${inTraces}`);
  await tx.execute(sql`delete from source_event s
    where ${chainSql("s", chain)} and s.trace_ref ${inTraces}`);
  await tx.execute(sql`delete from index_event i
    where ${chainSql("i", chain)} and i.evidence_ids && array(${seqsOf(chain, traces)})`);
  const turns = await tx.execute<{
    conversation_id: string | null;
    agent_id: string | null;
    principal_id: string | null;
  }>(sql`delete from turn t
    where ${chainSql("t", chain)} and t.trace_id ${inTraces}
    returning t.conversation_id, t.agent_id, t.principal_id`);
  for (const t of turns) {
    if (t.conversation_id !== null) {
      touch(touched, "conversation", String(t.conversation_id));
    }
    if (t.agent_id !== null) touch(touched, "agent", String(t.agent_id));
    if (t.principal_id !== null) {
      touch(touched, "principal", String(t.principal_id));
    }
  }
  const links = await tx.execute<{ kind: AggregateKind; id: string }>(
    sql`delete from evidence_link l
      where ${chainSql("l", chain)} and l.seq in ${seqsOf(chain, traces)}
      returning l.entity_kind::text as kind, l.entity_id::text as id`,
  );
  for (const l of links) touch(touched, l.kind, l.id);
  await tx.execute(sql`delete from normalize_skipped k
    where ${chainSql("k", chain)} and k.seq in ${seqsOf(chain, traces)}`);
}

/** Settles the aggregates of `kind` listed in `ids` (see the header). */
async function settleAggregates(
  tx: TenantTx,
  chain: LedgerContext,
  kind: AggregateKind,
  ids: readonly string[],
): Promise<void> {
  const t = sql.raw(kind);
  const own =
    kind === "environment_signal"
      ? sql`and a.signal::text not in (${LINKLESS_SIGNALS})`
      : sql``;
  await tx.execute(sql`
    with stale as (
      select a.id from ${t} a
      where ${chainSql("a", chain)} and a.id = any(${bigints(ids)}) ${own}),
    links as (
      select l.entity_id, min(l.seq) as first_seq, max(l.seq) as last_seq, count(*) as n
      from evidence_link l
      where ${chainSql("l", chain)} and l.entity_kind = ${kind}::entity_kind
        and l.entity_id in (select id from stale)
      group by l.entity_id),
    recomputed as (
      update ${t} a set first_seq = m.first_seq, last_seq = m.last_seq, evidence_count = m.n
      from links m where ${chainSql("a", chain)} and a.id = m.entity_id returning a.id)
    delete from ${t} a
    where ${chainSql("a", chain)} and a.id in (select id from stale)
      and not exists (select 1 from links m where m.entity_id = a.id)
      and not (${referencedBy(kind, chain)})`);
}

/**
 * Moves the `principal_id` of the touched conversations off a user that has no turn left in them:
 * to the principal of the remaining turn that names a user and has the highest evidence `seq`,
 * else to null. The normalizer processes traces in ledger order and keeps the user of the last one
 * (`coalesce` in `upsertConversations`), so this is the label a rebuild of the rest would give.
 * `turn.evidence_ids` is sorted, so its last element is the newest `seq` of the turn.
 */
async function repointConversations(
  tx: TenantTx,
  chain: LedgerContext,
  ids: readonly string[],
): Promise<void> {
  await tx.execute(sql`update conversation c
    set principal_id = (
      select t.principal_id from turn t
      where ${chainSql("t", chain)} and t.conversation_id = c.id and t.principal_id is not null
      order by t.evidence_ids[cardinality(t.evidence_ids)] desc nulls last, t.id desc limit 1)
    where ${chainSql("c", chain)} and c.id = any(${bigints(ids)}) and c.principal_id is not null
      and not exists (select 1 from turn u
        where ${chainSql("u", chain)} and u.conversation_id = c.id and u.principal_id = c.principal_id)`);
}

/** Deletes the rows nothing uses any more among the candidates the deleted rows pointed at. */
async function deleteOrphans(
  tx: TenantTx,
  chain: LedgerContext,
  touched: Touched,
): Promise<void> {
  if (touched.pipelines.size > 0) {
    await tx.execute(sql`delete from pipeline p
      where ${chainSql("p", chain)} and p.id = any(${bigints([...touched.pipelines])})
        and not exists (select 1 from step s where ${chainSql("s", chain)} and s.pipeline_id = p.id)`);
  }
  if (touched.versions.size === 0) return;
  const versions = await tx.execute<{ artifact_id: string }>(
    sql`delete from artifact_version v
      where ${chainSql("v", chain)} and v.id = any(${bigints([...touched.versions])})
        and not exists (select 1 from artifact_edge e where ${chainSql("e", chain)}
          and (e.input_version_id = v.id or e.output_version_id = v.id))
      returning v.artifact_id`,
  );
  const artifacts = [...new Set(versions.map((v) => String(v.artifact_id)))];
  if (artifacts.length === 0) return;
  await tx.execute(sql`delete from artifact a
    where ${chainSql("a", chain)} and a.id = any(${bigints(artifacts)})
      and not exists (select 1 from artifact_version v where ${chainSql("v", chain)} and v.artifact_id = a.id)`);
}

/**
 * Deletes the derived rows of `traceIds` in `chain` and settles what they touched (see the
 * header). The caller holds the cursor lock of the chain and the traces are already hidden from
 * the normalizer (they are in `end_user_erasure_trace`).
 */
export async function deleteDerivedOfTraces(
  tx: TenantTx,
  chain: LedgerContext,
  traceIds: readonly string[],
): Promise<void> {
  if (traceIds.length === 0) return;
  const touched: Touched = {
    pipelines: new Set(),
    versions: new Set(),
    aggregates: new Map(),
  };
  for (let i = 0; i < traceIds.length; i += TRACE_CHUNK) {
    await deleteChunk(tx, chain, traceIds.slice(i, i + TRACE_CHUNK), touched);
  }
  await deriveSignals(tx, chain, traceIds);
  const conversations = touched.aggregates.get("conversation");
  if (conversations !== undefined && conversations.size > 0) {
    await repointConversations(tx, chain, [...conversations]);
  }
  // A conversation references its agent and principal: conversation first.
  for (const kind of [
    "conversation",
    "principal",
    "agent",
    "environment_signal",
  ] as const) {
    const ids = touched.aggregates.get(kind);
    if (ids !== undefined && ids.size > 0) {
      await settleAggregates(tx, chain, kind, [...ids]);
    }
  }
  await deleteOrphans(tx, chain, touched);
}
