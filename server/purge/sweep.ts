/**
 * Physical purge of what was deleted more than the grace period ago (ADR-021). No cross-tenant
 * read of the app role: the database lists what is due and does each step itself, through two
 * SECURITY DEFINER functions owned by `ctxflow_purger` (migration 0075). A step locks the chain
 * and deletes at most `PURGE_BATCH` rows, so a big environment takes many short transactions,
 * across runs. Same shape as `text/sweep.ts`: the run is bounded by the Workers deadline and by a
 * batch budget, and starts at an item that rotates every minute so a cut run never starves the
 * rest. Run by the scheduled task `purge:sweep` (Node and Workers).
 */
import { z } from "zod";
import { PURGE_SCOPES, type PurgeScope } from "#shared/purge";
import { sql } from "drizzle-orm";
import { log } from "../log";
import { useDb } from "../utils/db";
import { deadlineReached } from "../utils/request-scope";
import { rotated } from "../utils/rotated";

/** Rows one step deletes at most. */
const PURGE_BATCH = 1000;
/** Steps one run takes at most: a big backlog goes on at the next runs. */
const MAX_STEPS_PER_RUN = 200;
/** Items (environments, projects, organizations) listed per run. */
const DUE_LIMIT = 100;

/** What one run did. */
export interface PurgeSweepResult {
  due: number;
  steps: number;
  rows: number;
  finished: number;
  failed: number;
}

const dueRow = z.object({
  scope: z.enum(PURGE_SCOPES),
  tenant_id: z.string(),
  project_id: z.string().nullable(),
  environment_id: z.string().nullable(),
});

const stepRow = z.object({
  rows_deleted: z.coerce.number(),
  finished: z.boolean(),
});

/** A purge target as the database lists it. */
interface Due {
  scope: PurgeScope;
  tenantId: string;
  projectId: string | null;
  environmentId: string | null;
}

/** Everything past its grace period, environments first. */
async function listDue(): Promise<Due[]> {
  const rows = await useDb().execute(
    sql`select scope, tenant_id, project_id, environment_id from ctxflow_purge_due(${DUE_LIMIT})`,
  );
  return rows.map((row) => {
    const r = dueRow.parse(row);
    return {
      scope: r.scope,
      tenantId: r.tenant_id,
      projectId: r.project_id,
      environmentId: r.environment_id,
    };
  });
}

/** One bounded step on one target (one transaction in the database). */
async function step(d: Due): Promise<{ rows: number; finished: boolean }> {
  const [row] = await useDb().execute(
    sql`select rows_deleted, finished from ctxflow_purge_step(${d.scope}, ${d.tenantId}, ${d.projectId}, ${d.environmentId}, ${PURGE_BATCH})`,
  );
  const r = stepRow.parse(row);
  return { rows: r.rows_deleted, finished: r.finished };
}

/** Purges what is due, in bounded steps, until nothing is left, the budget is used or the deadline is reached. */
export async function purgeDeleted(): Promise<PurgeSweepResult> {
  const result: PurgeSweepResult = {
    due: 0,
    steps: 0,
    rows: 0,
    finished: 0,
    failed: 0,
  };
  const due = await listDue();
  result.due = due.length;
  for (const d of rotated(due, Math.floor(Date.now() / 60_000))) {
    try {
      let done = false;
      while (!done && !deadlineReached() && result.steps < MAX_STEPS_PER_RUN) {
        result.steps += 1;
        const s = await step(d);
        result.rows += s.rows;
        done = s.finished;
      }
      if (done) result.finished += 1;
    } catch (error) {
      result.failed += 1;
      log.error(
        "purge.sweep_failed",
        {
          scope: d.scope,
          tenantId: d.tenantId,
          projectId: d.projectId,
          environmentId: d.environmentId,
        },
        error,
      );
    }
    if (deadlineReached() || result.steps >= MAX_STEPS_PER_RUN) break;
  }
  return result;
}
