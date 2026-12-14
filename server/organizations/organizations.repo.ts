/** All I/O of organizations: members, invitations, sessions, and the delete/restore/purge of `server/purge`. */
import { and, eq, gt, or, sql } from "drizzle-orm";
import {
  invitation,
  member,
  organization,
  session as sessionTable,
} from "../db/schema";
import { listPendingDeletions } from "../purge";
import {
  accountOrganizations,
  type AccountOrganizations,
} from "../purge/account";
import {
  deleteImpact,
  membersByRole,
  pendingInvitationCount,
} from "../purge/impact";
import {
  deleteOrganization,
  listPendingOrganizations,
  pendingOrganizationImpact,
  purgeOrganizationNow,
  restoreOrganization,
} from "../purge/organization";
import { useDb } from "../utils/db";
import { dbOf, type Tx } from "../utils/tenant";
import type { TransferMember } from "./organizations.rules";

export type { AccountOrganizations };

/** The organization an invitation is for, when the invitation is pending, unexpired and the organization is not deleted. */
export async function findPendingInvitationOrganization(
  invitationId: string,
): Promise<{ organizationName: string } | undefined> {
  const [row] = await useDb()
    .select({ organizationName: organization.name })
    .from(invitation)
    .innerJoin(organization, eq(organization.id, invitation.organizationId))
    .where(
      and(
        eq(invitation.id, invitationId),
        eq(invitation.status, "pending"),
        gt(invitation.expiresAt, sql`now()`),
        sql`not ctxflow_organization_deleted(${organization.id})`,
      ),
    );
  return row;
}

/**
 * Locks the rows of the caller and of `memberId` in the organization, in a fixed order (by member
 * id): opposite transfers between the same two members cannot deadlock.
 */
export async function lockTransferMembers(
  uow: Tx,
  tenantId: string,
  userId: string,
  memberId: string,
): Promise<TransferMember[]> {
  return dbOf(uow)
    .select({ id: member.id, userId: member.userId, role: member.role })
    .from(member)
    .where(
      and(
        eq(member.organizationId, tenantId),
        or(eq(member.userId, userId), eq(member.id, memberId)),
      ),
    )
    .orderBy(member.id)
    .for("update");
}

/** Sets the role of a member. */
export async function setMemberRole(
  uow: Tx,
  memberId: string,
  role: string,
): Promise<void> {
  await dbOf(uow).update(member).set({ role }).where(eq(member.id, memberId));
}

/** The organizations of a user that an account delete touches. */
export function findAccountOrganizations(
  userId: string,
): Promise<AccountOrganizations> {
  return accountOrganizations(useDb(), userId);
}

/** What deleting the organization takes with it. */
export function organizationDeleteImpact(uow: Tx, tenantId: string) {
  return deleteImpact(dbOf(uow), "organization", { tenantId });
}

/** The members of the organization by role. */
export function organizationMembersByRole(uow: Tx, tenantId: string) {
  return membersByRole(dbOf(uow), tenantId);
}

/** The number of pending invitations of the organization. */
export function organizationPendingInvitations(uow: Tx, tenantId: string) {
  return pendingInvitationCount(dbOf(uow), tenantId);
}

/** Marks the organization deleted (404 when it already is); moves the sessions that had it active. */
export function markOrganizationDeleted(
  organizationId: string,
  requestedBy: string,
) {
  return deleteOrganization(useDb(), organizationId, requestedBy);
}

/** The active organization of a session, null for none. */
export async function findSessionActiveOrganization(
  sessionId: string,
): Promise<string | null> {
  const [row] = await useDb()
    .select({ activeOrganizationId: sessionTable.activeOrganizationId })
    .from(sessionTable)
    .where(eq(sessionTable.id, sessionId));
  return row?.activeOrganizationId ?? null;
}

/** Undoes the delete of an organization within its grace period; the database checks that the user is an owner. */
export function restoreDeletedOrganization(
  organizationId: string,
  userId: string,
) {
  return restoreOrganization(useDb(), organizationId, userId);
}

/** "Delete now" of an organization pending deletion; the database checks that the user is an owner. */
export function purgeDeletedOrganization(
  organizationId: string,
  userId: string,
) {
  return purgeOrganizationNow(useDb(), organizationId, userId);
}

/** The organizations the user owns that are in their grace period. */
export function listDeletedOrganizations(userId: string) {
  return listPendingOrganizations(useDb(), userId);
}

/** What "Delete now" takes with a pending organization. */
export function deletedOrganizationImpact(
  organizationId: string,
  userId: string,
) {
  return pendingOrganizationImpact(useDb(), organizationId, userId);
}

/** The projects of the organization that are pending deletion. */
export function listDeletedProjects(tenantId: string) {
  return listPendingDeletions("project", tenantId, null);
}
