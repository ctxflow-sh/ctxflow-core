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
 * 2. The ledger rows, through `ctxflow_ledger_trim`, with the end-user lookup rows of the traces
 *    the cut removed (see `retention.repo.ts`).
 *
 * Every read is computed from `span` at read time, so nothing else needs to be settled: what the
 * retention deletes is what the reads stop seeing.
 *
 * No cross-tenant function: like `text:sweep`, the sweep lists the organizations (not under RLS),
 * and each environment is read and trimmed in transactions scoped to its project. It starts at an
 * organization that rotates every minute, rotates the environments of an organization the same
 * way (one backlog does not starve the others of its batch budget), and stops at the deadline of
 * the run (Workers).
 */
import { log } from "../log";
import { rotatedTenantIds } from "../text/text.service";
import { deadlineReached } from "../utils/request-scope";
import { rotatedNow } from "../utils/rotated";
import { withTenant, type Tx } from "../utils/tenant";
import * as retentionRepo from "./retention.repo";
import type { Cut, SeqTableName } from "./retention.repo";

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

/** Tables whose rows go with the ledger events they came from, in the order they are deleted. */
const BY_SEQ: readonly SeqTableName[] = ["span_text", "span"];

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

/** One short transaction scoped to the project of the cut. */
function inCut<T>(cut: Cut, fn: (uow: Tx) => Promise<T>): Promise<T> {
  return withTenant(cut.chain, fn, { projectId: cut.chain.projectId });
}

/** Applies the retention to one environment. Returns the ledger events deleted. */
async function trimEnvironment(cut: Cut, budget: Budget): Promise<number> {
  for (const table of BY_SEQ) {
    const drained = await drain(budget, BATCH, () =>
      inCut(cut, (uow) => retentionRepo.deleteSeqBatch(uow, cut, table, BATCH)),
    );
    if (!drained) return 0;
  }
  let trimmed = 0;
  await drain(
    budget,
    LEDGER_BATCH,
    () =>
      inCut(cut, (uow) =>
        retentionRepo.trimLedgerBatch(uow, cut, LEDGER_BATCH),
      ),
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
      const cuts = await withTenant(
        { tenantId },
        (uow) => retentionRepo.dueCuts(uow, tenantId),
        { snapshot: true },
      );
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
