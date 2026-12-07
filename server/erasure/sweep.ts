/**
 * Second half of the end-user erasure (ADR-021): the requests past their grace period. The
 * database lists what is due and does each step itself (`ctxflow_erasure_due`, `_step`, `_finish`:
 * SECURITY DEFINER, owner `ctxflow_purger`, migration 0079). A step tombstones at most
 * `ERASURE_BATCH` ledger rows (or deletes that many `span_text` or `span_projection` rows), so a
 * big erasure takes many short transactions across runs. When a step reports nothing left, the
 * derived data of the affected environments is rebuilt (`resetNormalization`, then
 * `requestNormalize`, as the cancel does: it may hold traces the request did not see) and
 * `_finish` closes the request: status `done`, counts, the
 * `purge_audit` row, no user data. Run by `purge:sweep`, under the same deadline and budget logic.
 */
import { sql } from "drizzle-orm";
import { z } from "zod";
import { log } from "../log";
import type { PurgeSweepResult } from "../purge/sweep";
import { requestNormalize } from "../normalize";
import { resetNormalization } from "../normalize/reset";
import { useDb } from "../utils/db";
import { deadlineReached } from "../utils/request-scope";
import { rotatedNow } from "../utils/rotated";

/** Rows one step touches at most. */
const ERASURE_BATCH = 1000;
/** Steps one run takes at most: a big backlog goes on at the next runs. */
const MAX_STEPS_PER_RUN = 200;
/** Requests listed per run. */
const DUE_LIMIT = 50;

/** What one run did (the same counters as the purge sweep). */
export type ErasureSweepResult = PurgeSweepResult;

const dueRow = z.object({
  id: z.string(),
  tenant_id: z.string(),
  project_id: z.string(),
});

const stepRow = z.object({
  rows_done: z.coerce.number(),
  complete: z.boolean(),
  environment_ids: z.array(z.string()),
});

/** One due request, as the database lists it. */
type Due = z.infer<typeof dueRow>;

/**
 * Steps one erasure until the database says nothing is left (or the budget or the deadline ends
 * the run), rebuilds the derived data of its environments and closes it. True when it is done.
 */
async function eraseOne(d: Due, result: ErasureSweepResult): Promise<boolean> {
  const db = useDb();
  let environments: string[] | null = null;
  while (
    environments === null &&
    !deadlineReached() &&
    result.steps < MAX_STEPS_PER_RUN
  ) {
    result.steps += 1;
    const [row] = await db.execute(
      sql`select rows_done, complete, environment_ids from ctxflow_erasure_step(${d.id}, ${ERASURE_BATCH})`,
    );
    const s = stepRow.parse(row);
    result.rows += s.rows_done;
    if (s.complete) environments = s.environment_ids;
  }
  if (environments === null) return false;
  const chains = environments.map((environmentId) => ({
    tenantId: d.tenant_id,
    projectId: d.project_id,
    environmentId,
  }));
  for (const chain of chains) await resetNormalization(chain);
  // Rebuild now, not at the next `normalize:sweep`: until then the environment shows no data.
  for (const chain of chains) requestNormalize(chain);
  const [row] = await db.execute(
    sql`select ctxflow_erasure_finish(${d.id}) as done`,
  );
  // False: a span arrived since the last step; the next run steps again.
  return z.object({ done: z.boolean() }).parse(row).done;
}

/** Runs the due erasures, in bounded steps, until nothing is left, the budget is used or the deadline is reached. */
export async function sweepErasures(): Promise<ErasureSweepResult> {
  const result: ErasureSweepResult = {
    due: 0,
    steps: 0,
    rows: 0,
    finished: 0,
    failed: 0,
  };
  const due = (
    await useDb().execute(
      sql`select id, tenant_id, project_id from ctxflow_erasure_due(${DUE_LIMIT})`,
    )
  ).map((r) => dueRow.parse(r));
  result.due = due.length;
  for (const d of rotatedNow(due)) {
    try {
      if (await eraseOne(d, result)) result.finished += 1;
    } catch (error) {
      result.failed += 1;
      log.error(
        "erasure.sweep_failed",
        { tenantId: d.tenant_id, projectId: d.project_id },
        error,
      );
    }
    if (deadlineReached() || result.steps >= MAX_STEPS_PER_RUN) break;
  }
  return result;
}
