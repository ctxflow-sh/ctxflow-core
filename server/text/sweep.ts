/**
 * Retention of the text (ADR-014): deletes the text of `span_text` older than the retention of
 * its project (`project.text_retention_days`, from its arrival). The row stays with its key and
 * size, `value` null and `expired_at` set, so a reader says "expired". Nothing else is touched:
 * the ledger, the metrics, the hashes, the ids and the lineage do not depend on the text.
 *
 * No cross-tenant function (no SECURITY DEFINER): the sweep lists the organizations (not under
 * RLS) and runs one `withTenant` transaction per organization, which sets `app.project_id` to
 * each of its projects in turn. Run by the scheduled task `text:sweep` (Node and Workers).
 */
import { and, eq, inArray, lt, sql } from "drizzle-orm";
import { organization, project, spanText } from "../db/schema";
import { log } from "../log";
import { deadlineReached } from "../utils/request-scope";
import { useDb } from "../utils/db";
import { withTenant } from "../utils/tenant";

/** Most rows one project expires per run; a larger backlog goes on at the next run. */
const SWEEP_BATCH = 5000;

/** What one run did. */
export interface TextSweepResult {
  tenants: number;
  projects: number;
  expired: number;
  failed: number;
}

/** Expires the text past its retention, in every project of every organization. */
export async function sweepExpiredText(): Promise<TextSweepResult> {
  const tenants = await useDb()
    .select({ id: organization.id })
    .from(organization);
  const result: TextSweepResult = {
    tenants: 0,
    projects: 0,
    expired: 0,
    failed: 0,
  };
  for (const { id: tenantId } of tenants) {
    if (deadlineReached()) break;
    try {
      const done = await withTenant({ tenantId }, async (tx) => {
        const projects = await tx
          .select({ id: project.id, days: project.textRetentionDays })
          .from(project)
          .where(eq(project.tenantId, tenantId));
        let expired = 0;
        for (const p of projects) {
          await tx.execute(
            sql`select set_config('app.project_id', ${p.id}, true)`,
          );
          const due = tx
            .select({ id: spanText.id })
            .from(spanText)
            .where(
              and(
                eq(spanText.tenantId, tenantId),
                eq(spanText.projectId, p.id),
                sql`${spanText.value} is not null`,
                lt(
                  spanText.receivedAt,
                  sql`now() - make_interval(days => ${p.days})`,
                ),
              ),
            )
            .limit(SWEEP_BATCH);
          const rows = await tx
            .update(spanText)
            .set({ value: null, expiredAt: sql`now()` })
            .where(
              and(
                eq(spanText.tenantId, tenantId),
                eq(spanText.projectId, p.id),
                inArray(spanText.id, due),
              ),
            )
            .returning({ id: spanText.id });
          expired += rows.length;
        }
        return { projects: projects.length, expired };
      });
      result.tenants += 1;
      result.projects += done.projects;
      result.expired += done.expired;
    } catch (error) {
      result.failed += 1;
      log.error("text.sweep_tenant_failed", { tenantId }, error);
    }
  }
  return result;
}
