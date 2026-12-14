/**
 * Retention of the evidence ledger. `environment.ledger_retention_days` = N (null keeps
 * everything). For each environment with a retention, the cut `S` is the last `seq` before the
 * first event received at or after the UTC day boundary of (now - N days), so everything with
 * `seq <= S` was received before that boundary (the first `seq` that is not old ends the prefix,
 * which keeps the cut a prefix even if the clocks of two app processes differ by a few ms).
 *
 * What goes, in this order, all in bounded batches (one short transaction each, so a cut run, a
 * crash or a deadline of Workers resumes at the next run: every step selects by condition):
 * 1. `span_text` and `span` rows with `seq <= S` (the span child tables go with their span).
 * 2. The ledger rows, through `ctxflow_ledger_trim` (migration 0076): `SECURITY DEFINER`, owned by
 *    `ctxflow_purger`, stores the floor `(seq, hash)` of the last deleted event in the same call
 *    that deletes, and refuses anything newer than the cut. The app role has no DELETE on the ledger.
 *    In the same transaction `ctxflow_end_user_trace_trim` (migration 0079) deletes the end-user
 *    lookup rows whose trace has no event left above the floor.
 *
 * Every read is computed from `span` at read time, so nothing else needs to be settled: what the
 * retention deletes is what the reads stop seeing.
 *
 * The cut is found with the index `evidence_event_received_idx`: the first event received at or
 * after the boundary, and the smallest `seq` among the events within one second after it (the
 * clocks of two app processes may differ by less than that); `ctxflow_ledger_trim` refuses
 * anything newer than the boundary whatever this says.
 *
 * No cross-tenant function: like `text:sweep`, the sweep lists the organizations (not under RLS),
 * and each environment is read and trimmed in transactions scoped to its project. It starts at an
 * organization that rotates every minute, rotates the environments of an organization the same
 * way (one backlog does not starve the others of its batch budget), and stops at the deadline of
 * the run (Workers).
 */
import { and, eq, inArray, isNull, sql, type SQL } from "drizzle-orm";
import type { PgColumn, PgTable } from "drizzle-orm/pg-core";
import { environment, span, spanText } from "../db/schema";
import type { LedgerContext } from "../ledger";
import { log } from "../log";
import { inChain } from "../analytics/slice.repo";
import { inProject, rotatedTenantIds } from "../text/sweep";
import { rotatedNow } from "../utils/rotated";
import { deadlineReached } from "../utils/request-scope";
import { withTenant, dbOf } from "../utils/tenant";

/** Rows of a table one transaction deletes. */
const BATCH = 1000;
/** Ledger events one `ctxflow_ledger_trim` call deletes (the function allows up to 10000). */
const LEDGER_BATCH = 5000;
/** Batches one organization may run per run: a heavy backlog goes on at the next runs. */
const MAX_BATCHES_PER_TENANT = 40;

/** What one run did. */
export interface LedgerSweepResult {
  tenants: number;
  environments: number;
  /** Ledger events deleted. */
  trimmed: number;
  failed: number;
}

/** An environment with a retention, and the cut of its ledger. */
interface Cut {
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
 * one read-only transaction, one probe per environment (pipelined, one round trip).
 */
function dueCuts(tenantId: string): Promise<Cut[]> {
  return withTenant(
    { tenantId },
    async (uow) => {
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
                chain: {
                  tenantId,
                  projectId: e.projectId,
                  environmentId: e.id,
                },
                upTo: Number(row.cut),
              },
            ]
          : [];
      });
    },
    { snapshot: true },
  );
}

/** A table with an `id`, the chain key columns and the `seq` of the ledger event the row came from. */
interface SeqTable extends PgTable {
  id: PgColumn;
  tenantId: PgColumn;
  projectId: PgColumn;
  environmentId: PgColumn;
  seq: PgColumn;
}

/** Tables whose rows go with the ledger events they came from, by `seq`. */
const BY_SEQ: readonly SeqTable[] = [spanText, span];

/** Deletes one batch of rows of `table` with `seq <= upTo`; returns how many. */
async function deleteSeqBatch(
  { chain, upTo }: Cut,
  table: SeqTable,
): Promise<number> {
  return withTenant(
    chain,
    async (uow) => {
      const tx = dbOf(uow);
      const rows = await tx
        .delete(table)
        .where(
          inArray(
            table.id,
            tx
              .select({ id: table.id })
              .from(table)
              .where(
                and(...inChain(table, chain), sql`${table.seq} <= ${upTo}`),
              )
              .limit(BATCH),
          ),
        )
        .returning({ id: table.id });
      return rows.length;
    },
    { projectId: chain.projectId },
  );
}

/** Deletes one batch of the ledger events of the cut through `ctxflow_ledger_trim`; returns how many. */
async function trimLedgerBatch({ chain, upTo }: Cut): Promise<number> {
  return withTenant(
    chain,
    async (uow) => {
      const tx = dbOf(uow);
      const [row] = await tx.execute<{ n: number }>(
        sql`select ctxflow_ledger_trim(${chain.tenantId}, ${chain.projectId}, ${chain.environmentId}, ${upTo}::bigint, ${LEDGER_BATCH}::integer) as n`,
      );
      // The end-user lookup rows of the traces the cut removed, in the same transaction.
      await tx.execute(
        sql`select ctxflow_end_user_trace_trim(${chain.tenantId}, ${chain.projectId}, ${chain.environmentId})`,
      );
      return row?.n ?? 0;
    },
    { projectId: chain.projectId },
  );
}

/** Spends batches of one organization: false once the run must stop (deadline or batch budget). */
class Budget {
  private used = 0;
  take(): boolean {
    if (deadlineReached() || this.used >= MAX_BATCHES_PER_TENANT) return false;
    this.used += 1;
    return true;
  }
}

/** Runs `batch` until it returns fewer rows than `size`; false when the budget ended first. */
async function drain(
  budget: Budget,
  size: number,
  batch: () => Promise<number>,
  count: (n: number) => void = () => {},
): Promise<boolean> {
  for (;;) {
    if (!budget.take()) return false;
    const n = await batch();
    count(n);
    if (n < size) return true;
  }
}

/** Applies the retention to one environment. Returns the ledger events deleted. */
async function trimEnvironment(cut: Cut, budget: Budget): Promise<number> {
  for (const table of BY_SEQ) {
    if (!(await drain(budget, BATCH, () => deleteSeqBatch(cut, table)))) {
      return 0;
    }
  }
  let trimmed = 0;
  await drain(
    budget,
    LEDGER_BATCH,
    () => trimLedgerBatch(cut),
    (n) => {
      trimmed += n;
    },
  );
  return trimmed;
}

/** Applies the ledger retention of every environment that has one, in every organization. */
export async function sweepLedgerRetention(): Promise<LedgerSweepResult> {
  const result: LedgerSweepResult = {
    tenants: 0,
    environments: 0,
    trimmed: 0,
    failed: 0,
  };
  for (const tenantId of await rotatedTenantIds()) {
    if (deadlineReached()) break;
    try {
      const cuts = await dueCuts(tenantId);
      result.tenants += 1;
      const budget = new Budget();
      for (const cut of rotatedNow(cuts)) {
        result.environments += 1;
        const trimmed = await trimEnvironment(cut, budget);
        result.trimmed += trimmed;
        if (trimmed > 0) {
          log.info("ledger.trimmed", {
            tenantId,
            environmentId: cut.chain.environmentId,
            trimmed,
          });
        }
      }
    } catch (error) {
      result.failed += 1;
      log.error("ledger.sweep_tenant_failed", { tenantId }, error);
    }
  }
  return result;
}
