/**
 * Retention of the text (ADR-014): deletes the text of `span_text` older than the retention of
 * its project (`project.text_retention_days`, from its arrival). The row stays with its key and
 * size, `value` null and `expired_at` set, so a reader says "expired". Nothing else is touched:
 * the ledger, the metrics, the hashes, the ids and the lineage do not depend on the text.
 *
 * No cross-tenant function (no SECURITY DEFINER): the sweep lists the organizations (not under
 * RLS); per organization one short read-only transaction finds the projects with due text (one
 * probe on the partial index per project, pipelined); then each due project is expired in
 * batches, one short transaction per batch, until it is done, the organization has used its
 * batches of the run, or the deadline of the run (Workers) is reached. The run starts at an organization that rotates every minute, so a cut
 * run never starves the organizations at the end of the list. Run by the scheduled task
 * `text:sweep` (Node and Workers).
 */
import { and, eq, inArray, lt, sql } from "drizzle-orm";
import { organization, project, spanText } from "../db/schema";
import { log } from "../log";
import { deadlineReached } from "../utils/request-scope";
import { rotated } from "../utils/rotated";
import { useDb } from "../utils/db";
import { withTenant, type TenantTx } from "../utils/tenant";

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

/** A project and its retention. */
interface Retention {
  id: string;
  days: number;
}

/** The text of `p` past its retention (live rows only: the partial index `span_text_live_idx`). */
function due(tenantId: string, p: Retention) {
  return and(
    eq(spanText.tenantId, tenantId),
    eq(spanText.projectId, p.id),
    sql`${spanText.value} is not null`,
    lt(spanText.receivedAt, sql`now() - make_interval(days => ${p.days})`),
  );
}

/** Sets `app.project_id` for the RLS of `span_text` (transaction-local). */
export function inProject(tx: TenantTx, projectId: string) {
  return tx.execute(
    sql`select set_config('app.project_id', ${projectId}, true)`,
  );
}

/** Projects of the organization with text past their retention: one read-only transaction. */
function dueProjects(tenantId: string): Promise<Retention[]> {
  return withTenant(
    { tenantId },
    async (tx) => {
      const projects = await tx
        .select({ id: project.id, days: project.textRetentionDays })
        .from(project)
        .where(eq(project.tenantId, tenantId));
      // Queued together (one round trip): each probe runs right after its own `set_config`.
      const probes = projects.map((p) =>
        Promise.all([
          inProject(tx, p.id),
          tx
            .select({ id: spanText.id })
            .from(spanText)
            .where(due(tenantId, p))
            .limit(1),
        ]),
      );
      const found = await Promise.all(probes);
      return projects.filter((_, i) => (found[i]?.[1].length ?? 0) > 0);
    },
    { snapshot: true },
  );
}

/** Expires one batch of the project's due text; returns how many rows. */
async function expireBatch(tenantId: string, p: Retention): Promise<number> {
  const rows = await withTenant(
    { tenantId },
    (tx) =>
      tx
        .update(spanText)
        .set({ value: null, expiredAt: sql`now()` })
        .where(
          and(
            eq(spanText.tenantId, tenantId),
            eq(spanText.projectId, p.id),
            inArray(
              spanText.id,
              tx
                .select({ id: spanText.id })
                .from(spanText)
                .where(due(tenantId, p))
                .limit(SWEEP_BATCH),
            ),
          ),
        )
        .returning({ id: spanText.id }),
    { projectId: p.id },
  );
  return rows.length;
}

/** The list rotated to start at `minute mod length`, so each element leads a run in turn. */
export function rotated<T>(list: readonly T[], minute: number): T[] {
  if (list.length === 0) return [];
  const start = minute % list.length;
  return [...list.slice(start), ...list.slice(0, start)];
}

/** Ids of every organization (not under RLS), rotated to start at one that changes every minute. */
export async function rotatedTenantIds(): Promise<string[]> {
  const tenants = await useDb()
    .select({ id: organization.id })
    .from(organization)
    .orderBy(organization.id);
  return rotated(
    tenants.map((t) => t.id),
    Math.floor(Date.now() / 60_000),
  );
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
      const projects = await dueProjects(tenantId);
      result.tenants += 1;
      let batches = 0;
      for (const p of projects) {
        result.projects += 1;
        while (!deadlineReached() && batches < MAX_BATCHES_PER_TENANT) {
          batches += 1;
          const n = await expireBatch(tenantId, p);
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
