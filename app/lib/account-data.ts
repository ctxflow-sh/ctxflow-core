/** Shapes and copy helpers shared by the account and data components (release 0.4.0). */

import { plural } from "@/lib/format";
import type { OrgRole } from "#shared/access";

import type { DeleteImpact } from "#shared/purge";

/** Days a deleted project, environment or organization is hidden before it is purged (ADR-021). */
export const PURGE_GRACE_DAYS = 7;

/** Which thing a danger zone deletes. */
export type DeleteScope =
  "project" | "environment" | "organization" | "account";

export type { DeleteImpact };

const ROLE_ORDER: OrgRole[] = ["owner", "admin", "member", "viewer"];

/** `3 viewers and 1 admin`; null when the counts are all zero. */
export function rolesLabel(
  counts: Partial<Record<OrgRole, number>>,
): string | null {
  const parts = ROLE_ORDER.flatMap((role) => {
    const n = counts[role] ?? 0;
    return n > 0 ? [plural(n, role)] : [];
  });
  if (parts.length === 0) return null;
  return parts.length === 1
    ? (parts[0] ?? null)
    : `${parts.slice(0, -1).join(", ")} and ${parts[parts.length - 1]}`;
}

/** `3 viewers and 1 admin lose access`; null when nobody loses it. */
export function accessLossLabel(
  counts: Partial<Record<OrgRole, number>>,
): string | null {
  const list = rolesLabel(counts);
  if (list === null) return null;
  const total = Object.values(counts).reduce((a, b) => a + (b ?? 0), 0);
  return `${list} ${total === 1 ? "loses" : "lose"} access`;
}

/** An organization that blocks the account delete: the user is its only owner (R3). */
export interface BlockedOrganization {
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
export interface EndUserCounts {
  environment: string;
  traces: number;
  spans: number;
  conversations: number;
  turns: number;
}

/** An end-user erasure inside its grace period (hidden now, erased for good at `eraseAt`). */
export interface PendingErasure {
  userId: string;
  /** ISO time of the physical erase. */
  eraseAt: string;
}
