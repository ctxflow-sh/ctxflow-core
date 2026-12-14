/**
 * Writes the text of a request in the transaction of its ledger append: the rows of
 * `span_text`. «Store text» is read before the request is split ({@link projectStoresText}), so a
 * project with it off drops the content and keeps the span; the append reads it again, so a
 * switch between the two reads writes no text.
 *
 * Retention of the text ({@link sweepExpiredText}): deletes the text of `span_text` older than the
 * retention of its project (`project.text_retention_days`, from its arrival). The row stays with its
 * key and size, `value` null and `expired_at` set, so a reader says "expired". Nothing else is
 * touched: the ledger, the metrics, the hashes, the ids and the lineage do not depend on the text.
 *
 * No cross-tenant function (no SECURITY DEFINER): the sweep lists the organizations (not under
 * RLS); per organization one short read-only transaction finds the projects with due text (one
 * probe on the partial index per project, pipelined); then each due project is expired in
 * batches, one short transaction per batch, until it is done, the organization has used its
 * batches of the run, or the deadline of the run (Workers) is reached. The run starts at an
 * organization that rotates every minute, so a cut run never starves the organizations at the end
 * of the list. Run by the scheduled task `text:sweep` (Node and Workers).
 */
import type { IngestBatch } from "../ingest";
import type { AppendHook, LedgerContext } from "../ledger";
import { log } from "../log";
import { deadlineReached } from "../utils/request-scope";
import { rotatedNow } from "../utils/rotated";
import { withTenant } from "../utils/tenant";
import * as textRepo from "./text.repo";
import { textRows } from "./text.rules";

/** «Store text» of the project of `chain` (false when the project is gone). One short read. */
export function projectStoresText(
  chain: Pick<LedgerContext, "tenantId" | "projectId">,
): Promise<boolean> {
  return withTenant(chain, (uow) => textRepo.storesText(uow, chain), {
    projectId: chain.projectId,
  });
}

/**
 * The append hook that stores the texts of `ingest`; undefined when it has none. It reads «Store
 * text» again in the transaction and writes nothing when it is off.
 */
export function textHook(
  chain: LedgerContext,
  ingest: Pick<IngestBatch, "texts">,
): AppendHook | undefined {
  const { texts } = ingest;
  if (texts.length === 0) return undefined;
  return async (tx, spanSeqs) => {
    const rows = textRows(chain, texts, spanSeqs);
    if (!(await textRepo.lockStoresText(tx, chain))) return;
    await textRepo.insertTexts(tx, rows);
  };
}

/** Rows one transaction expires. */
const SWEEP_BATCH = 1000;
/**
 * Batches one organization may run per run: a heavy backlog goes on at the next runs, so it does
 * not hold back the other organizations (the start also rotates).
 */
const MAX_BATCHES_PER_TENANT = 20;

/** What one run did. */
export interface TextSweepResult {
  tenants: number;
  projects: number;
  expired: number;
  failed: number;
}

/** Ids of every organization (not under RLS), rotated to start at one that changes every minute. */
export async function rotatedTenantIds(): Promise<string[]> {
  return rotatedNow(await textRepo.listTenantIds());
}

/** Expires the text past its retention, in every project of every organization. */
export async function sweepExpiredText(): Promise<TextSweepResult> {
  const result: TextSweepResult = {
    tenants: 0,
    projects: 0,
    expired: 0,
    failed: 0,
  };
  for (const tenantId of await rotatedTenantIds()) {
    if (deadlineReached()) break;
    try {
      const projects = await withTenant(
        { tenantId },
        (uow) => textRepo.dueProjects(uow, tenantId),
        { snapshot: true },
      );
      result.tenants += 1;
      let batches = 0;
      for (const p of projects) {
        result.projects += 1;
        while (!deadlineReached() && batches < MAX_BATCHES_PER_TENANT) {
          batches += 1;
          const n = await withTenant(
            { tenantId },
            (uow) => textRepo.expireBatch(uow, tenantId, p, SWEEP_BATCH),
            { projectId: p.id },
          );
          result.expired += n;
          if (n < SWEEP_BATCH) break;
        }
      }
    } catch (error) {
      result.failed += 1;
      log.error("text.sweep_tenant_failed", { tenantId }, error);
    }
  }
  return result;
}
