import { DEFAULT_ENVIRONMENTS } from "#shared/tenancy";

/**
 * The default environments of a new project, in the order of `DEFAULT_ENVIRONMENTS`. One statement
 * gives every row the same `now()`: a distinct creation time per environment (`base` plus its
 * index, in ms) keeps the listing, ordered by creation, in that order.
 */
export function defaultEnvironments(
  tenantId: string,
  projectId: string,
  ledgerRetentionDays: number | null,
  base: number,
) {
  return DEFAULT_ENVIRONMENTS.map((env, index) => ({
    id: crypto.randomUUID(),
    tenantId,
    projectId,
    createdAt: new Date(base + index),
    ledgerRetentionDays,
    ...env,
  }));
}
