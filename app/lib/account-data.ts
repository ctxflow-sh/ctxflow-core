/** Shapes and copy helpers shared by the account and data components (release 0.4.0). */

import { plural } from "@/lib/format";
import type { OrgRole } from "#shared/access";

/** Days a deleted project, environment or organization is hidden before it is purged (ADR-021). */
export const PURGE_GRACE_DAYS = 7;

/** Which thing a danger zone deletes. */
export type DeleteScope =
  "project" | "environment" | "organization" | "account";

/** What a delete takes with it; every count is real data the server counted (R4). */
export interface DeleteImpact {
  /**
   * Members that lose access, by role. Only an organization delete has it: members belong to the
   * organization, not to a project or an environment. Omit it for the other scopes.
   */
  membersLosingAccess?: Partial<Record<OrgRole, number>>;
  /** Contained counts; `null` when the scope cannot hold that kind (an environment has no projects). */
  projects: number | null;
  environments: number | null;
  spans: number;
  activeApiKeys: number;
  /** ISO time of the last accepted span, `null` when nothing was ever ingested. */
  lastIngestAt: string | null;
  /** Organizations that go with the account because the user is their only member (R3). */
  alsoDeletesOrganizations?: string[];
}

const ROLE_ORDER: OrgRole[] = ["owner", "admin", "member", "viewer"];

/** `3 viewers and 1 admin lose access`; null when nobody loses it. */
export function accessLossLabel(
  counts: Partial<Record<OrgRole, number>>,
): string | null {
  const parts = ROLE_ORDER.flatMap((role) => {
    const n = counts[role] ?? 0;
    return n > 0 ? [plural(n, role)] : [];
  });
  if (parts.length === 0) return null;
  const list =
    parts.length === 1
      ? parts[0]
      : `${parts.slice(0, -1).join(", ")} and ${parts[parts.length - 1]}`;
  const total = Object.values(counts).reduce((a, b) => a + (b ?? 0), 0);
  return `${list} ${total === 1 ? "loses" : "lose"} access`;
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

/** Usage of the current month against the configured quota (see the 0.4.0 volume rules). */
export interface VolumeUsage {
  spans: number;
  quota: number;
  /** Spans at which `/v1/traces` answers 429; null when the limit has no hard cap. */
  hardCap: number | null;
  /** ISO time when the counter resets (start of next month). */
  resetsAt: string;
}

/** An end-user erasure inside its grace period (hidden now, erased for good at `eraseAt`). */
export interface PendingErasure {
  userId: string;
  /** ISO time of the physical erase. */
  eraseAt: string;
}
