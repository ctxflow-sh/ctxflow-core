/**
 * Days a deleted organization, project or environment is kept before `purge:sweep` deletes it for
 * good (ADR-021). The database enforces the same value (`ctxflow_purge_grace()`, migration 0075);
 * this copy is for messages and for the date `markDeleted` returns.
 */
export const PURGE_GRACE_DAYS = 7;

/** What can be deleted. */
export const PURGE_SCOPES = ["environment", "project", "organization"] as const;
export type PurgeScope = (typeof PURGE_SCOPES)[number];

/** Ids that name each kind of target (the tenant is always the caller's, never from the client). */
export interface PurgeIds {
  organization: { tenantId: string };
  project: { tenantId: string; projectId: string };
  environment: { tenantId: string; projectId: string; environmentId: string };
}
