/** Pure rules of organizations: invitation ids, the parties of an ownership transfer, impact totals. */
import type { DeleteImpact } from "#shared/purge";
import { conflict, forbidden, notFound } from "../errors";

/** Better Auth ids are long random strings; anything else cannot be an invitation. */
const INVITATION_ID = /^[A-Za-z0-9_-]{16,64}$/;

/** Whether `id` can be the id of an invitation. */
export function isInvitationId(id: string): boolean {
  return INVITATION_ID.test(id);
}

/** A member row of the transfer, as the repo locks it. */
export interface TransferMember {
  id: string;
  userId: string;
  role: string;
}

/**
 * The two members of an ownership transfer, from the locked rows. 404 when either is missing or
 * they are the same member, 403 when the caller is not an owner, 409 when the target already is one.
 */
export function resolveTransferParties(
  rows: readonly TransferMember[],
  userId: string,
  memberId: string,
): { self: TransferMember; target: TransferMember } {
  const self = rows.find((r) => r.userId === userId);
  const target = rows.find((r) => r.id === memberId);
  if (!target || !self || target.id === self.id) {
    throw notFound("Member not found");
  }
  if (self.role !== "owner") throw forbidden();
  if (target.role === "owner") {
    throw conflict("That member is already an owner");
  }
  return { self, target };
}

/** The impact of deleting an account: the sum of the impacts of the organizations that go with it. */
export function sumDeleteImpacts(
  impacts: readonly DeleteImpact[],
  organizationNames: string[],
): DeleteImpact {
  const total: DeleteImpact = {
    projects: 0,
    environments: 0,
    spans: 0,
    activeApiKeys: 0,
    lastIngestAt: null,
    alsoDeletesOrganizations: organizationNames,
  };
  for (const impact of impacts) {
    total.projects = (total.projects ?? 0) + (impact.projects ?? 0);
    total.environments = (total.environments ?? 0) + (impact.environments ?? 0);
    total.spans += impact.spans;
    total.activeApiKeys += impact.activeApiKeys;
    if (
      impact.lastIngestAt !== null &&
      (total.lastIngestAt === null || impact.lastIngestAt > total.lastIngestAt)
    ) {
      total.lastIngestAt = impact.lastIngestAt;
    }
  }
  return total;
}
