import type { DeleteImpact } from "#shared/purge";
import {
  deleteImpact,
  membersByRole,
  pendingInvitationCount,
} from "../../purge/impact";

/** What deleting the organization removes, with the members who lose access by role. Owner only. */
export default defineEventHandler(async (event): Promise<DeleteImpact> => {
  const ctx = await requirePermission(event, { organization: ["delete"] });
  return withTenant(
    ctx,
    async (tx) => ({
      ...(await deleteImpact(tx, "organization", { tenantId: ctx.tenantId })),
      membersLosingAccess: await membersByRole(tx, ctx.tenantId),
      pendingInvitations: await pendingInvitationCount(tx, ctx.tenantId),
    }),
    { snapshot: true },
  );
});
