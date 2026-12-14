/**
 * All I/O of the ledger retention: the probe that finds the cut of each environment, the batch
 * deletes of the rows that go with the ledger events (`span_text`, `span`) and the ledger trim
 * through `ctxflow_ledger_trim` (migration 0076): `SECURITY DEFINER`, owned by `ctxflow_purger`,
 * stores the floor `(seq, hash)` of the last deleted event in the same call that deletes, and
 * refuses anything newer than the cut. The app role has no DELETE on the ledger. In the same
 * transaction `ctxflow_end_user_trace_trim` (migration 0079) deletes the end-user lookup rows whose
 * trace has no event left above the floor.
 *
 * The cut is found with the index `evidence_event_received_idx`: the first event received at or
 * after the boundary, and the smallest `seq` among the events within one second after it (the
 * clocks of two app processes may differ by less than that); `ctxflow_ledger_trim` refuses
 * anything newer than the boundary whatever this says.
 */
import { and, eq, inArray, isNull, sql, type SQL } from "drizzle-orm";
import type { PgColumn, PgTable } from "drizzle-orm/pg-core";
import { inChain } from "../analytics/slice";
import { environment, span, spanText } from "../db/schema";
import type { LedgerContext } from "../ledger";
import { inProject } from "../text/text.repo";
import { dbOf, type Tx } from "../utils/tenant";

/** An environment with a retention, and the cut of its ledger. */
export interface Cut {
  chain: LedgerContext;
  /** Highest `seq` to delete. */
  upTo: number;
}

/** Raw SQL filter of one chain, for statements written by hand. */
function chainSql(alias: string, chain: LedgerContext): SQL {
  const a = sql.raw(alias);
  return sql`${a}.tenant_id = ${chain.tenantId} and ${a}.project_id = ${chain.projectId} and ${a}.environment_id = ${chain.environmentId}`;
}

/**
 * The environments of the organization whose ledger has events to delete, with the cut of each:
 * one probe per environment (pipelined, one round trip). Meant for a read-only transaction.
 */
export async function dueCuts(uow: Tx, tenantId: string): Promise<Cut[]> {
  const tx = dbOf(uow);
  const envs = await tx
    .select({
      id: environment.id,
      projectId: environment.projectId,
      days: environment.ledgerRetentionDays,
    })
    .from(environment)
    .where(
      and(
        eq(environment.tenantId, tenantId),
        // A deleted environment belongs to the purge.
        isNull(environment.deletedAt),
      ),
    );
  const withRetention = envs.flatMap((e) =>
    e.days === null ? [] : [{ ...e, days: e.days }],
  );
  const probes = withRetention.map((e) => {
    const chain = { tenantId, projectId: e.projectId, environmentId: e.id };
    return Promise.all([
      inProject(tx, e.projectId),
      tx.execute<{ cut: string; due: boolean }>(sql`
        with cutoff as (
          select date_trunc('day', now() at time zone 'UTC' - make_interval(days => ${e.days}))
            at time zone 'UTC' as at),
        first_new as (
          select v.received_at from evidence_event v, cutoff
          where ${chainSql("v", chain)} and v.received_at >= cutoff.at
          order by v.received_at, v.seq limit 1),
        cut as (
          select coalesce(
            (select min(v.seq) - 1 from evidence_event v, cutoff, first_new
              where ${chainSql("v", chain)} and v.received_at >= cutoff.at
                and v.received_at <= first_new.received_at + interval '1 second'),
            (select h.seq from evidence_chain_head h where ${chainSql("h", chain)}),
            0) as seq)
        select cut.seq::text as cut,
          exists (select 1 from evidence_event v
            where ${chainSql("v", chain)} and v.seq <= cut.seq) as due
        from cut`),
    ]);
  });
  const found = await Promise.all(probes);
  return withRetention.flatMap((e, i) => {
    const row = found[i]?.[1][0];
    return row?.due === true
      ? [
          {
            chain: { tenantId, projectId: e.projectId, environmentId: e.id },
            upTo: Number(row.cut),
          },
        ]
      : [];
  });
}

/** A table with an `id`, the chain key columns and the `seq` of the ledger event the row came from. */
interface SeqTable extends PgTable {
  id: PgColumn;
  tenantId: PgColumn;
  projectId: PgColumn;
  environmentId: PgColumn;
  seq: PgColumn;
}

/** The tables whose rows go with the ledger events they came from, by `seq`. */
const SEQ_TABLES = { span_text: spanText, span } satisfies Record<
  string,
  SeqTable
>;

/** Name of a table of `SEQ_TABLES`. */
export type SeqTableName = keyof typeof SEQ_TABLES;

/** Deletes one batch of rows of `tableName` with `seq <= upTo`; returns how many. */
export async function deleteSeqBatch(
  uow: Tx,
  { chain, upTo }: Cut,
  tableName: SeqTableName,
  limit: number,
): Promise<number> {
  const tx = dbOf(uow);
  const table: SeqTable = SEQ_TABLES[tableName];
  const rows = await tx
    .delete(table)
    .where(
      inArray(
        table.id,
        tx
          .select({ id: table.id })
          .from(table)
          .where(and(...inChain(table, chain), sql`${table.seq} <= ${upTo}`))
          .limit(limit),
      ),
    )
    .returning({ id: table.id });
  return rows.length;
}

/** Deletes one batch of the ledger events of the cut through `ctxflow_ledger_trim`; returns how many. */
export async function trimLedgerBatch(
  uow: Tx,
  { chain, upTo }: Cut,
  limit: number,
): Promise<number> {
  const tx = dbOf(uow);
  const [row] = await tx.execute<{ n: number }>(
    sql`select ctxflow_ledger_trim(${chain.tenantId}, ${chain.projectId}, ${chain.environmentId}, ${upTo}::bigint, ${limit}::integer) as n`,
  );
  // The end-user lookup rows of the traces the cut removed, in the same transaction.
  await tx.execute(
    sql`select ctxflow_end_user_trace_trim(${chain.tenantId}, ${chain.projectId}, ${chain.environmentId})`,
  );
  return row?.n ?? 0;
}
