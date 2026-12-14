/** All I/O of organizations: members, invitations, sessions, and the impact reads of `server/purge`. */
import { and, eq, gt, or, sql } from "drizzle-orm";
import {
  invitation,
  member,
  organization,
  session as sessionTable,
} from "../db/schema";
import * as purgeRepo from "../purge/purge.repo";
import { useDb } from "../utils/db";
import { dbOf, type Tx } from "../utils/tenant";
import type { TransferMember } from "./organizations.rules";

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

/** What deleting the organization takes with it. */
export function organizationDeleteImpact(uow: Tx, tenantId: string) {
  return purgeRepo.deleteImpact(uow, "organization", { tenantId });
}

/** The members of the organization by role. */
export function organizationMembersByRole(uow: Tx, tenantId: string) {
  return purgeRepo.membersByRole(uow, tenantId);
}

/** The number of pending invitations of the organization. */
export function organizationPendingInvitations(uow: Tx, tenantId: string) {
  return purgeRepo.pendingInvitationCount(uow, tenantId);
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
