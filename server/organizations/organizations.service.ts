/** Use cases of organizations: invitations, ownership transfer, and delete / restore / purge. */
import type { DeleteImpact } from "#shared/purge";
import * as purge from "../purge/purge.service";
import { forbidden, notFound } from "../errors";
import { requireUserId, type TenantContext } from "../utils/tenant-context";
import { withTenant } from "../utils/tenant";
import * as repo from "./organizations.repo";
import {
  isInvitationId,
  resolveTransferParties,
  sumDeleteImpacts,
} from "./organizations.rules";

/** What a pending invitation says to the holder of its id; 404 for anything that is not a live invitation. */
export async function getInvitationPreview(
  id: string,
): Promise<repo.InvitationPreviewRow> {
  if (!isInvitationId(id)) throw notFound("Invitation not found");
  const row = await repo.findPendingInvitationPreview(id);
  if (row === undefined) throw notFound("Invitation not found");
  return row;
}

/**
 * Makes `memberId` an owner and the caller an admin, in one transaction. Both rows are locked in a
 * fixed order so two concurrent requests cannot both succeed.
 */
export async function transferOwnership(
  ctx: TenantContext,
  memberId: string,
): Promise<void> {
  if (ctx.role !== "owner") {
    throw forbidden("Only an owner can transfer ownership");
  }
  const userId = requireUserId(ctx);
  await withTenant(ctx, async (uow) => {
    const rows = await repo.lockTransferMembers(
      uow,
      ctx.tenantId,
      userId,
      memberId,
    );
    const { self, target } = resolveTransferParties(rows, userId, memberId);
    await repo.setMemberRole(uow, target.id, "owner");
    await repo.setMemberRole(uow, self.id, "admin");
  });
}

/**
 * What deleting the account takes with it (the organizations the user is alone in, one snapshot
 * each) and the organizations that block it.
 */
export async function getAccountDeleteImpact(userId: string) {
  const found = await purge.accountOrganizations(userId);
  const impacts: DeleteImpact[] = [];
  for (const org of found.alone) {
    impacts.push(
      await withTenant(
        { tenantId: org.id },
        (uow) => repo.organizationDeleteImpact(uow, org.id),
        { snapshot: true },
      ),
    );
  }
  return {
    impact: sumDeleteImpacts(
      impacts,
      found.alone.map((o) => o.name),
    ),
    blocking: found.blocking,
  };
}

/** What deleting the organization takes with it, with the members that lose access and the pending invitations; one snapshot. */
export function getOrganizationDeleteImpact(ctx: TenantContext) {
  return withTenant(
    ctx,
    async (uow) => ({
      ...(await repo.organizationDeleteImpact(uow, ctx.tenantId)),
      membersLosingAccess: await repo.organizationMembersByRole(
        uow,
        ctx.tenantId,
      ),
      pendingInvitations: await repo.organizationPendingInvitations(
        uow,
        ctx.tenantId,
      ),
    }),
    { snapshot: true },
  );
}

/** Deletes the organization (404 when already marked) and moves every session that had it active. */
export function deleteOrganization(ctx: TenantContext) {
  return purge.deleteOrganization(ctx.tenantId, requireUserId(ctx));
}

/** The active organization of a session, null for none. */
export function getSessionActiveOrganization(
  sessionId: string,
): Promise<string | null> {
  return repo.findSessionActiveOrganization(sessionId);
}

/** Undoes the delete of an organization within its grace period; the database checks that the user is an owner. */
export function restoreOrganization(
  organizationId: string,
  userId: string,
): Promise<void> {
  return purge.restoreOrganization(organizationId, userId);
}

/** "Delete now" of an organization pending deletion; the database checks that the user is an owner. */
export function purgeOrganization(
  organizationId: string,
  userId: string,
): Promise<void> {
  return purge.purgeOrganizationNow(organizationId, userId);
}

/** The organizations the user owns that are in their grace period. */
export function listDeletedOrganizations(userId: string) {
  return purge.listPendingOrganizations(userId);
}

/** What "Delete now" takes with a pending organization. */
export function getDeletedOrganizationImpact(
  organizationId: string,
  userId: string,
) {
  return purge.pendingOrganizationImpact(organizationId, userId);
}

/** The projects of the organization that are pending deletion. */
export function listDeletedProjects(tenantId: string) {
  return purge.listPendingDeletions("project", tenantId, null);
}
