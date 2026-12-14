/**
 * Pure rules of the deletion state machine: which refusal each status of the database functions
 * (`ctxflow_cancel_deletion`, `ctxflow_expedite_deletion`, `ctxflow_pending_impact`) means, the ids
 * a scope takes, and the sole-owner rule of an account delete.
 */
import type { OrgRole } from "#shared/access";
import type {
  PurgeIds,
  PurgeNowStatus,
  PurgeScope,
  RestoreStatus,
} from "#shared/purge";
import { conflict, forbidden, notFound, type DomainError } from "../errors";

/** What one purge or erasure sweep run did. */
export interface PurgeSweepResult {
  due: number;
  steps: number;
  rows: number;
  finished: number;
  failed: number;
}

/** When the physical purge may start for something deleted now. */
export interface MarkedDeleted {
  deletedAt: Date;
  purgeAfter: Date;
}

/** The organizations of a user that an account delete touches. */
export interface AccountOrganizations {
  /** Only member: deleted with the account. */
  alone: { id: string; name: string }[];
  /** Only owner, with other members: blocks the delete. */
  blocking: {
    id: string;
    name: string;
    members: number;
    /** The other members by role. */
    others: Partial<Record<OrgRole, number>>;
  }[];
}

const NOT_FOUND = {
  environment: "Environment not found",
  project: "Project not found",
  organization: "Organization not found",
} as const;

/** The 404 of a target that is missing or already deleted. */
export function notFoundError(scope: PurgeScope): DomainError<"NOT_FOUND"> {
  return notFound(NOT_FOUND[scope]);
}

/** The ids the database functions take: the project and environment are null when the scope has none. */
export function argsOf(scope: PurgeScope, ids: PurgeIds[PurgeScope]) {
  const projectId = "projectId" in ids ? ids.projectId : null;
  const environmentId = "environmentId" in ids ? ids.environmentId : null;
  const needs = { environment: 2, project: 1, organization: 0 }[scope];
  const given = [projectId, environmentId].filter((id) => id !== null).length;
  if (given !== needs) {
    throw new Error(`markDeleted: ids do not match scope ${scope}`);
  }
  return { projectId, environmentId };
}

type Refusal = DomainError<"FORBIDDEN" | "NOT_FOUND" | "CONFLICT">;

/** What a status of `ctxflow_cancel_deletion` or `ctxflow_expedite_deletion` means for the caller, when it is not a success. */
function refusal(
  action: "restore" | "expedite",
  status: Exclude<RestoreStatus | PurgeNowStatus, "restored" | "expedited">,
  scope: PurgeScope,
): Refusal {
  switch (status) {
    case "forbidden":
      return forbidden("Forbidden");
    case "not_pending":
      return notFoundError(scope);
    case "parent_deleted": {
      const parent = scope === "environment" ? "project" : "organization";
      const of = scope === "environment" ? "environment" : "project";
      return conflict(
        action === "restore"
          ? `The ${parent} of this ${of} is deleted: restore the ${parent} first`
          : `The ${parent} of this ${of} is deleted: delete the ${parent} now instead`,
      );
    }
    case "purge_started":
      return conflict(
        "The grace period is over or the purge has started: it cannot be undone",
      );
  }
}

/** Throws the refusal of a status that is not `restored`. */
export function assertRestored(scope: PurgeScope, status: RestoreStatus) {
  if (status !== "restored") throw refusal("restore", status, scope);
}

/** Throws the refusal of a status that is not `expedited`. */
export function assertExpedited(scope: PurgeScope, status: PurgeNowStatus) {
  if (status !== "expedited") throw refusal("expedite", status, scope);
}

/** Throws the refusal of the status of `ctxflow_pending_impact` when it is not `ok`. */
export function assertPendingImpact(
  scope: PurgeScope,
  status: "ok" | "forbidden" | "not_pending",
) {
  if (status === "forbidden") throw forbidden("Forbidden");
  if (status === "not_pending") throw notFoundError(scope);
}

/** Throws the sole-owner 409 when the account is the only owner of an organization that has other members. */
export function assertAccountDeletable(found: AccountOrganizations): void {
  if (found.blocking.length === 0) return;
  const list = found.blocking
    .map((o) => `${o.name} (${o.members} members)`)
    .join(", ");
  throw conflict(
    `You are the only owner of ${list}. Transfer the owner role or delete the organization first.`,
  );
}

/** The 409 of a delete that would leave an organization without an owner (`member_keep_owner`). */
export function lastOwnerError(): DomainError<"CONFLICT"> {
  return conflict(
    "An organization would be left without an owner. Transfer the owner role or delete the organization first.",
  );
}
