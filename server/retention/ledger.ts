/**
 * Retention of the evidence ledger (ADR-021). `environment.ledger_retention_days` = N (null keeps
 * everything). For each environment with a retention, the cut `S` is the last `seq` before the
 * first event received at or after the UTC day boundary of (now - N days), so everything with
 * `seq <= S` was received before that boundary (the first `seq` that is not old ends the prefix,
 * which keeps the cut a prefix even if the clocks of two app processes differ by a few ms).
 *
 * What goes, in this order, all in bounded batches (one short transaction each, so a cut run, a
 * crash or a deadline of Workers resumes at the next run: every step selects by condition):
 * 1. Per-trace derived rows (turn, tool_call, call_operation, context_item, step, artifact_edge,
 *    index_event, source_event) whose evidence is entirely `<= S` (`evidence_ids` is sorted, so
 *    its last element is the largest). A trace that crosses the cut keeps its rows (and keeps
 *    pointing at some deleted `seq`); the signals (S1-S6) are re-derived for the traces that
 *    lost their turn (`deriveSignals`: exact, incremental).
 * 2. `evidence_link` rows with `seq <= S` and the aggregates they justified.
 * 3. `span_text`, `span_projection` and `normalize_skipped` rows with `seq <= S`.
 * 4. The ledger rows, through `ctxflow_ledger_trim` (migration 0076): `SECURITY DEFINER`, owned by
 *    `ctxflow_purger`, stores the floor `(seq, hash)` of the last deleted event in the same call
 *    that deletes, and refuses anything newer than the cut. The app role has no DELETE on the ledger.
 *    In the same transaction `ctxflow_end_user_trace_trim` (migration 0079) deletes the end-user
 *    lookup rows whose trace has no event left above the floor.
 *
 * Rule for the aggregates (agent, principal, conversation, environment_signal, artifact,
 * artifact_version, pipeline): an aggregate is an entity, not an event, so it is not deleted just
 * because its oldest evidence goes. Step 2 deletes the links; then, in every run and by condition
 * (so a crash or a deadline never leaves one behind), each aggregate with `first_seq <= S` is
 * settled: with links left it gets `first_seq`, `last_seq` and `evidence_count` from them; with no
 * link and no remaining row that references it (a turn, a conversation) it is deleted; with no
 * link but still referenced, by a turn of a trace that crosses the cut, it is kept with its range
 * clamped to start after the floor (`first_seq = S + 1`, `evidence_count = 0`): it has no
 * evidence of its own left, only the reference. So an agent, principal, conversation or S9/S10
 * signal never keeps a `first_seq` at or below the floor. Conversation, then principal, then agent
 * (a conversation references the other two). artifact_version, artifact and pipeline have no
 * evidence column: they are deleted when no remaining edge or step uses them.
 *
 * What is NOT rebuilt: a trace that crosses the cut keeps its per-trace rows (turn, tool_call,
 * ...) and their `evidence_ids`, which still list some `seq` below the floor. So `first_seq` of
 * S1-S6 (the minimum over per-trace contributions) can be below the floor while such a trace
 * contributes, and goes when its turn goes. The times a signal row holds (`first_seen`,
 * `last_seen`) and the other counters of a kept aggregate are not recomputed: they say when it was
 * first and last seen. Consequence: an aggregate whose evidence is all old and that nothing
 * remaining references is gone, as the ledger rows that proved it are.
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
import {
  artifact,
  artifactEdge,
  artifactVersion,
  callOperation,
  contextItem,
  environment,
  indexEvent,
  normalizeCursor,
  normalizeSkipped,
  pipeline,
  sourceEvent,
  spanProjection,
  spanText,
  step,
  toolCall,
  turn,
} from "../db/schema";
import { DERIVED_SIGNALS } from "../../shared/capabilities";
import type { LedgerContext } from "../ledger";
import { log } from "../log";
import { inChain } from "../normalize/store";
import { deriveSignals } from "../normalize/signals";
import { inProject, rotatedTenantIds } from "../text/sweep";
import { rotated } from "../utils/rotated";
import { deadlineReached } from "../utils/request-scope";
import { withTenant, type TenantTx } from "../utils/tenant";

/** Rows of a derived or side table one transaction deletes. */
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
export function chainSql(alias: string, chain: LedgerContext): SQL {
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
    async (tx) => {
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
            // A deleted environment belongs to the purge (ADR-021).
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

/**
 * Locks the normalizer cursor of the chain (creating the row when missing), the lock the runner
 * holds for a whole batch: a retention batch waits for the batch in flight and the runner never
 * sees half-deleted rows. Same as `resetNormalization`.
 */
async function lockCursor(tx: TenantTx, chain: LedgerContext): Promise<void> {
  await tx.insert(normalizeCursor).values(chain).onConflictDoNothing();
  await tx
    .select({ lastSeq: normalizeCursor.lastSeq })
    .from(normalizeCursor)
    .where(inChain(normalizeCursor, chain))
    .for("update");
}

/** A table with an `id` and the chain key columns. */
interface ChainTable extends PgTable {
  id: PgColumn;
  tenantId: PgColumn;
  projectId: PgColumn;
  environmentId: PgColumn;
}

/** A per-trace derived table: its rows carry the `seq` values that justify them. */
interface PerTraceTable extends ChainTable {
  evidenceIds: PgColumn;
}

/** A table whose rows carry the `seq` of the ledger event they came from. */
interface SeqTable extends ChainTable {
  seq: PgColumn;
}

/** Per-trace tables in FK order: children before the rows they reference. */
const PER_TRACE: readonly PerTraceTable[] = [
  artifactEdge,
  step,
  indexEvent,
  sourceEvent,
  contextItem,
  callOperation,
  toolCall,
  turn,
];

/**
 * Deletes one batch of the rows of `table` whose evidence is entirely `<= upTo`; returns how many.
 * A row with no evidence is left alone. For `turn` it also re-derives the signals of the traces
 * that lost their turn.
 */
async function deleteDerivedBatch(
  { chain, upTo }: Cut,
  table: PerTraceTable,
): Promise<number> {
  return withTenant(
    chain,
    async (tx) => {
      await lockCursor(tx, chain);
      const old = tx
        .select({ id: table.id })
        .from(table)
        .where(
          and(
            inChain(table, chain),
            sql`cardinality(${table.evidenceIds}) > 0`,
            sql`${table.evidenceIds}[cardinality(${table.evidenceIds})] <= ${upTo}`,
          ),
        )
        .limit(BATCH);
      if (table === turn) {
        const gone = await tx
          .delete(turn)
          .where(and(inChain(turn, chain), inArray(turn.id, old)))
          .returning({ traceId: turn.traceId });
        await deriveSignals(
          tx,
          chain,
          gone.map((r) => r.traceId),
        );
        return gone.length;
      }
      const gone = await tx
        .delete(table)
        .where(and(inChain(table, chain), inArray(table.id, old)))
        .returning({ id: table.id });
      return gone.length;
    },
    { projectId: chain.projectId },
  );
}

/** SQL: some remaining row references aggregate `a` of `kind` (so it cannot be deleted). */
export function referencedBy(kind: AggregateKind, chain: LedgerContext): SQL {
  if (kind === "environment_signal") return sql`false`;
  const column = sql.raw(`${kind}_id`);
  const turns = sql`exists (select 1 from turn r where ${chainSql("r", chain)}
    and r.${column} = a.id)`;
  if (kind === "conversation") return turns;
  return sql`${turns} or exists (select 1 from conversation r
    where ${chainSql("r", chain)} and r.${column} = a.id)`;
}

/** Deletes one batch of `evidence_link` rows with `seq <= upTo`; returns how many. */
async function deleteLinkBatch({ chain, upTo }: Cut): Promise<number> {
  return withTenant(
    chain,
    async (tx) => {
      await lockCursor(tx, chain);
      const gone = await tx.execute<{ n: number }>(sql`
        with gone as (
          delete from evidence_link l
          where l.ctid in (
            select o.ctid from evidence_link o
            where ${chainSql("o", chain)} and o.seq <= ${upTo} limit ${BATCH})
          returning 1)
        select count(*)::int as n from gone`);
      return gone[0]?.n ?? 0;
    },
    { projectId: chain.projectId },
  );
}

/** Aggregates that have `evidence_link` rows, in FK order (a conversation references the others). */
const AGGREGATES = [
  "conversation",
  "principal",
  "agent",
  "environment_signal",
] as const;
export type AggregateKind = (typeof AGGREGATES)[number];

/** S1-S6 have no links (they follow their per-trace contributions); the others do. */
export const LINKLESS_SIGNALS = sql.join(
  DERIVED_SIGNALS.map((signal) => sql`${signal}`),
  sql`, `,
);

/**
 * Settles one batch of the aggregates of `kind` with `first_seq <= upTo` (see the header): those
 * with links left are recomputed from them, those with no link and no reference are deleted, those
 * with no link that something remaining references are clamped to start after the floor. Selects
 * by condition, so every row it handles stops matching and the loop ends. Returns the rows handled.
 */
async function settleAggregateBatch(
  { chain, upTo }: Cut,
  kind: AggregateKind,
): Promise<number> {
  return withTenant(
    chain,
    async (tx) => {
      await lockCursor(tx, chain);
      const t = sql.raw(kind);
      const own =
        kind === "environment_signal"
          ? sql`and a.signal::text not in (${LINKLESS_SIGNALS})`
          : sql``;
      const rows = await tx.execute<{ n: number }>(sql`
        with stale as (
          select a.id from ${t} a
          where ${chainSql("a", chain)} and a.first_seq <= ${upTo} ${own}
          order by a.id limit ${BATCH}),
        links as (
          select l.entity_id, min(l.seq) as first_seq, max(l.seq) as last_seq, count(*) as n
          from evidence_link l
          where ${chainSql("l", chain)} and l.entity_kind = ${kind}::entity_kind
            and l.entity_id in (select id from stale)
          group by l.entity_id),
        recomputed as (
          update ${t} a set first_seq = m.first_seq, last_seq = m.last_seq, evidence_count = m.n
          from links m where ${chainSql("a", chain)} and a.id = m.entity_id returning a.id),
        removed as (
          delete from ${t} a
          where ${chainSql("a", chain)} and a.id in (select id from stale)
            and not exists (select 1 from links m where m.entity_id = a.id)
            and not (${referencedBy(kind, chain)}) returning a.id),
        clamped as (
          update ${t} a set first_seq = ${upTo + 1}, last_seq = greatest(a.last_seq, ${upTo + 1}),
            evidence_count = 0
          where ${chainSql("a", chain)} and a.id in (select id from stale)
            and not exists (select 1 from links m where m.entity_id = a.id)
            and (${referencedBy(kind, chain)}) returning a.id)
        select count(*)::int as n from stale`);
      return rows[0]?.n ?? 0;
    },
    { projectId: chain.projectId },
  );
}

/** A kind of row that is deleted when nothing uses it any more (no evidence column of its own). */
interface Orphans {
  table: ChainTable;
  /** The row is used by nothing that remains. */
  unused: (chain: LedgerContext) => SQL;
}

/** Pipelines no step runs in, artifact versions no edge points at, artifacts with no version: in that order. */
const ORPHANS: readonly Orphans[] = [
  {
    table: pipeline,
    unused: (chain) =>
      sql`not exists (select 1 from step s where ${chainSql("s", chain)} and s.pipeline_id = pipeline.id)`,
  },
  {
    table: artifactVersion,
    unused: (chain) =>
      sql`not exists (select 1 from artifact_edge e where ${chainSql("e", chain)}
        and (e.input_version_id = artifact_version.id or e.output_version_id = artifact_version.id))`,
  },
  {
    table: artifact,
    unused: (chain) =>
      sql`not exists (select 1 from artifact_version v where ${chainSql("v", chain)} and v.artifact_id = artifact.id)`,
  },
];

/** Deletes one batch of the rows of `kind` that nothing uses any more; returns how many. */
async function deleteOrphanBatch(
  { chain }: Cut,
  kind: Orphans,
): Promise<number> {
  const { table } = kind;
  return withTenant(
    chain,
    async (tx) => {
      await lockCursor(tx, chain);
      const rows = await tx
        .delete(table)
        .where(
          inArray(
            table.id,
            tx
              .select({ id: table.id })
              .from(table)
              .where(and(inChain(table, chain), kind.unused(chain)))
              .limit(BATCH),
          ),
        )
        .returning({ id: table.id });
      return rows.length;
    },
    { projectId: chain.projectId },
  );
}

/** Tables whose rows go with the ledger events they came from, by `seq`. */
const BY_SEQ: readonly SeqTable[] = [spanText, spanProjection];

/** Deletes one batch of rows of `table` with `seq <= upTo`; returns how many. */
async function deleteSeqBatch(
  { chain, upTo }: Cut,
  table: SeqTable,
): Promise<number> {
  return withTenant(
    chain,
    async (tx) => {
      const rows = await tx
        .delete(table)
        .where(
          inArray(
            table.id,
            tx
              .select({ id: table.id })
              .from(table)
              .where(and(inChain(table, chain), sql`${table.seq} <= ${upTo}`))
              .limit(BATCH),
          ),
        )
        .returning({ id: table.id });
      return rows.length;
    },
    { projectId: chain.projectId },
  );
}

/** Deletes the dead letters (`normalize_skipped`) with `seq <= upTo`: their events are gone. */
async function deleteSkipped({ chain, upTo }: Cut): Promise<void> {
  await withTenant(
    chain,
    (tx) =>
      tx
        .delete(normalizeSkipped)
        .where(
          and(
            inChain(normalizeSkipped, chain),
            sql`${normalizeSkipped.seq} <= ${upTo}`,
          ),
        ),
    { projectId: chain.projectId },
  );
}

/** Deletes one batch of the ledger events of the cut through `ctxflow_ledger_trim`; returns how many. */
async function trimLedgerBatch({ chain, upTo }: Cut): Promise<number> {
  return withTenant(
    chain,
    async (tx) => {
      const [row] = await tx.execute<{ n: number }>(
        sql`select ctxflow_ledger_trim(${chain.tenantId}, ${chain.projectId}, ${chain.environmentId}, ${upTo}::bigint, ${LEDGER_BATCH}::integer) as n`,
      );
      // The end-user lookup rows of the traces the cut removed (ADR-021), in the same transaction.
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
  for (const table of PER_TRACE) {
    if (!(await drain(budget, BATCH, () => deleteDerivedBatch(cut, table)))) {
      return 0;
    }
  }
  if (!(await drain(budget, BATCH, () => deleteLinkBatch(cut)))) return 0;
  for (const kind of AGGREGATES) {
    if (!(await drain(budget, BATCH, () => settleAggregateBatch(cut, kind)))) {
      return 0;
    }
  }
  for (const kind of ORPHANS) {
    if (!(await drain(budget, BATCH, () => deleteOrphanBatch(cut, kind)))) {
      return 0;
    }
  }
  for (const table of BY_SEQ) {
    if (!(await drain(budget, BATCH, () => deleteSeqBatch(cut, table)))) {
      return 0;
    }
  }
  if (!budget.take()) return 0;
  await deleteSkipped(cut);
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
      for (const cut of rotated(cuts, Math.floor(Date.now() / 60_000))) {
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
