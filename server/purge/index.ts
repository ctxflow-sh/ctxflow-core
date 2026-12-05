/**
 * Soft delete of an environment, a project or an organization (ADR-021). The database function
 * `ctxflow_mark_deleted` does it in the caller's transaction: it sets `deleted_at` (or the
 * organization marker), revokes the API keys and writes the `requested` row of the audit. From
 * then on the row policies hide the target and the key lookup rejects its keys; `purge:sweep`
 * (`./sweep.ts`) deletes the data once the grace period has passed.
 */
import { sql } from "drizzle-orm";
import { z } from "zod";
import {
  PURGE_GRACE_DAYS,
  type PurgeIds,
  type PurgeScope,
} from "#shared/purge";
import { withTenant, type TenantTx } from "../utils/tenant";

const DAY_MS = 86_400_000;

/** When the physical purge may start for something deleted now. */
export interface MarkedDeleted {
  deletedAt: Date;
  purgeAfter: Date;
}

const NOT_FOUND = {
  environment: "Environment not found",
  project: "Project not found",
  organization: "Organization not found",
} as const;

const markedRow = z.object({ at: z.coerce.date().nullable() });

/** The ids the function takes: the project and environment are null when the scope has none. */
function argsOf(scope: PurgeScope, ids: PurgeIds[PurgeScope]) {
  const projectId = "projectId" in ids ? ids.projectId : null;
  const environmentId = "environmentId" in ids ? ids.environmentId : null;
  const needs = { environment: 2, project: 1, organization: 0 }[scope];
  const given = [projectId, environmentId].filter((id) => id !== null).length;
  if (given !== needs) {
    throw new Error(`markDeleted: ids do not match scope ${scope}`);
  }
  return { projectId, environmentId };
}

/**
 * `markDeleted` on a transaction where `app.tenant_id` is already set (`withTenant`, or
 * `organization.ts` for callers outside a request). Returns null when the live target does not
 * exist. Use it to put more writes in the same transaction as the mark.
 */
export async function markDeletedIn<S extends PurgeScope>(
  tx: TenantTx,
  scope: S,
  ids: PurgeIds[S],
  requestedBy: string,
): Promise<MarkedDeleted | null> {
  const { projectId, environmentId } = argsOf(scope, ids);
  const [row] = await tx.execute(
    sql`select ctxflow_mark_deleted(${scope}, ${ids.tenantId}, ${projectId}, ${environmentId}, ${requestedBy}) as at`,
  );
  const { at } = markedRow.parse(row);
  if (at === null) return null;
  return {
    deletedAt: at,
    purgeAfter: new Date(at.getTime() + PURGE_GRACE_DAYS * DAY_MS),
  };
}

/** The 404 of a target that is missing or already deleted. */
export function notFoundError(scope: PurgeScope) {
  return createError({ statusCode: 404, statusMessage: NOT_FOUND[scope] });
}

/**
 * Marks the target deleted and returns when it becomes purgeable. `ids.tenantId` is the caller's
 * tenant (the function refuses any other). A target that is missing or already deleted is a 404.
 * Deleting a project or an organization marks every environment under it, so each one is purged
 * on its own schedule and nothing of them is readable meanwhile.
 */
export function markDeleted<S extends PurgeScope>(
  scope: S,
  ids: PurgeIds[S],
  requestedBy: string,
): Promise<MarkedDeleted> {
  return withTenant({ tenantId: ids.tenantId }, async (tx) => {
    const marked = await markDeletedIn(tx, scope, ids, requestedBy);
    if (marked === null) throw notFoundError(scope);
    return marked;
  });
}
