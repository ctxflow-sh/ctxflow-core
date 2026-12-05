import { sql, type SQL } from "drizzle-orm";

/**
 * Ids of the live environments of a project, as a subquery: `environment_id in ${...}`. Required
 * by reads that span a whole project (RLS hides a deleted `environment` row, not the rows under it).
 */
export function liveEnvironmentIds(tenantId: string, projectId: string): SQL {
  return sql`(select le.id from environment le
    where le.tenant_id = ${tenantId} and le.project_id = ${projectId} and le.deleted_at is null)`;
}
