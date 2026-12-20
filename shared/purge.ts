/**
 * Days a deleted organization, project or environment is kept before `purge:sweep` deletes it for
 * good. The database enforces the same value (`ctxflow_purge_grace()`, migration 0075);
 * this copy is for messages and for the date `markDeleted` returns.
 */
export const PURGE_GRACE_DAYS = 7;
