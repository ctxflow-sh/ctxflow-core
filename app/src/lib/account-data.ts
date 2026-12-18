/** Shapes and copy helpers shared by the account and data components (release 0.4.0). */

import { plural } from "@/lib/format";
import type { OrgRole } from "#shared/access";
import type {
  ErasureSearchBody as EndUserSearchResult,
  OrganizationsAccountImpactBody,
  OrganizationsOrganizationImpactBody,
  PurgeDeleteImpactBody,
} from "@/generated/api/types.gen";

export { PURGE_GRACE_DAYS } from "#shared/purge";

/** Which thing a danger zone deletes. */
export type DeleteScope =
  "project" | "environment" | "organization" | "account";

/**
 * What a delete takes with it, whatever the scope: the counts every delete has, plus the ones only an
 * organization delete (members, invitations) or an account delete (organizations that go with it) adds.
 */
export type DeleteImpact = PurgeDeleteImpactBody &
  Partial<
    Pick<
      OrganizationsOrganizationImpactBody,
      "membersLosingAccess" | "pendingInvitations"
    >
  > &
  Partial<Pick<OrganizationsAccountImpactBody, "alsoDeletesOrganizations">>;

/** Read-only line of a settings section for a role that may not edit it. */
export const OWNER_OR_ADMIN_ONLY = "Only an owner or an admin can change this.";

const ROLE_ORDER: OrgRole[] = ["owner", "admin", "member", "viewer"];

/** `3 viewers and 1 admin`; null when the counts are all zero. `adjective` goes before each role (`2 other owners`). */
export function rolesLabel(
  counts: Partial<Record<OrgRole, number>>,
  adjective = "",
): string | null {
  const parts = ROLE_ORDER.flatMap((role) => {
    const n = counts[role] ?? 0;
    return n > 0 ? [plural(n, `${adjective}${role}`)] : [];
  });
  if (parts.length === 0) return null;
  return parts.length === 1
    ? (parts[0] ?? null)
    : `${parts.slice(0, -1).join(", ")} and ${parts[parts.length - 1]}`;
}

/**
 * `3 viewers and 1 admin lose access`; null when nobody loses it. With `includesYou` the counts hold
 * the current user (the delete is owner-only, or the user is the sole member), so it reads
 * `You lose access` or `You and 2 other owners lose access`.
 */
export function accessLossLabel(
  counts: Partial<Record<OrgRole, number>>,
  includesYou = false,
): string | null {
  const total = Object.values(counts).reduce((a, b) => a + (b ?? 0), 0);
  if (!includesYou) {
    const list = rolesLabel(counts);
    if (list === null) return null;
    return `${list} ${total === 1 ? "loses" : "lose"} access`;
  }
  if (total === 0) return null;
  // `counts` come from the server's `countByRole` (first role of a comma list), so the user is one owner.
  // The user is counted once: take it from the owners (or the first role present).
  const youRole = counts.owner ? "owner" : ROLE_ORDER.find((r) => counts[r]);
  const others = rolesLabel(
    youRole ? { ...counts, [youRole]: (counts[youRole] ?? 0) - 1 } : counts,
    "other ",
  );
  return others === null ? "You lose access" : `You and ${others} lose access`;
}

/** Who can cancel a delete, for each scope: the organization is an owner-only action. */
const RESTORED_BY: Record<DeleteScope, string | null> = {
  environment: "An owner or admin",
  project: "An owner or admin",
  organization: "An owner",
  account: null,
};

/**
 * The restore promise of a delete with a grace period, shared by the confirmation dialog and the
 * toast after it: `An owner or admin can cancel the deletion until then.`; null where nothing can be restored.
 */
export function restoreNotice(scope: DeleteScope): string | null {
  const who = RESTORED_BY[scope];
  return who === null ? null : `${who} can cancel the deletion until then.`;
}

/**
 * The restore promise for the toast after a delete: `an owner or admin can cancel the deletion from the
 * project page until then`; null where nothing can be restored.
 */
export function cancelNotice(scope: DeleteScope, where: string): string | null {
  const who = RESTORED_BY[scope];
  return who === null
    ? null
    : `${who.toLowerCase()} can cancel the deletion ${where} until then`;
}

/** An organization that blocks the account delete: the user is its only owner. */
export interface BlockedOrganization {
  id: string;
  organization: string;
  members: number;
  /** The other members by role; when missing the message only says how many. */
  others?: Partial<Record<OrgRole, number>>;
}

/** Row of the members table. */
export interface MemberRow {
  id: string;
  userId: string;
  email: string;
  role: OrgRole;
}

/** Result counts of an end-user search in one environment. */
export type EndUserCounts = EndUserSearchResult["rows"][number];

/** An end-user erasure inside its grace period (hidden now, erased for good at `eraseAt`). */
export type PendingErasure = NonNullable<EndUserSearchResult["pending"]>;
