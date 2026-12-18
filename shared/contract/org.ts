/**
 * Contract of the organization lifecycle: the delete of the account and of the active
 * organization (impact, grace period, restore, purge now), the hand-over of ownership, and the
 * public preview of an invitation.
 */
import { z } from "zod";
import {
  accountDeleteImpactSchema,
  deleteImpactSchema,
  deleteOrganizationResultSchema,
  pendingDeletionSchema,
  pendingOrganizationSchema,
  purgeNowResultSchema,
  restoreOrganizationBodySchema,
  restoreResultSchema,
} from "../purge";
import { transferOwnershipSchema } from "../tenancy";
import { errors, sessionErrors, tenantErrors } from "./errors";
import { idSchema, noInput, route } from "./conventions";

/** What the invitation page shows of a pending invitation to whoever holds its id. */
const invitationPreviewSchema = z.object({
  organizationName: z.string(),
  inviterEmail: z.string(),
  role: z.string(),
  /** The email the invitation was sent to. */
  email: z.string(),
  /** An account with that email exists: the person signs in instead of creating one. */
  accountExists: z.boolean(),
});

export const orgContract = {
  invitationPreview: {
    get: route({
      method: "GET",
      path: "/invitation-preview/{id}",
      operationId: "getInvitationPreview",
      tags: ["Organization"],
      summary: "What a pending invitation says to the holder of its id",
      description:
        "Public (no session): for the page of a person who opened an invitation link. It returns the organization name, the inviter email, the role, the invited email and whether that email already has an account. The id is the proof; every miss (bad shape, unknown, expired, answered, cancelled, organization deleted) is the same 404.",
    })
      .meta({ status: "done", audience: "internal" })
      .input(z.object({ id: z.string() }))
      .output(invitationPreviewSchema)
      .errors({
        NOT_FOUND: errors.NOT_FOUND,
        VALIDATION: errors.VALIDATION,
      }),
  },
  account: {
    deleteImpact: route({
      method: "GET",
      path: "/account/delete-impact",
      operationId: "getAccountDeleteImpact",
      tags: ["Organization"],
      summary: "What deleting the signed-in account removes and what blocks it",
      description:
        "The organizations the user is the only member of go with the account (their counts are summed). One where they are the only owner of other members blocks it.",
    })
      .meta({ status: "done", audience: "internal" })
      .input(noInput)
      .output(accountDeleteImpactSchema)
      .errors(sessionErrors),
  },
  deleted: {
    list: route({
      method: "GET",
      path: "/organization/deleted",
      operationId: "listDeletedOrganizations",
      tags: ["Organization"],
      summary: "Deleted organizations that can still be restored",
      description:
        "The organizations of the caller, as owner, that are deleted and inside their grace period, with when each one is purged.",
    })
      .meta({ status: "done", audience: "internal" })
      .input(noInput)
      .output(z.array(pendingOrganizationSchema))
      .errors(sessionErrors),
    projects: route({
      method: "GET",
      path: "/organization/deleted-projects",
      operationId: "listDeletedProjects",
      tags: ["Organization"],
      summary:
        "Deleted projects of the active organization that can be restored",
      description: "Owner and admin.",
    })
      .meta({ status: "done", audience: "internal" })
      .input(noInput)
      .output(z.array(pendingDeletionSchema))
      .errors(tenantErrors),
  },
  deleteImpact: {
    get: route({
      method: "GET",
      path: "/organization/delete-impact",
      operationId: "getOrganizationDeleteImpact",
      tags: ["Organization"],
      summary: "What deleting the active organization removes",
      description: "With the members who lose access, by role. Owner only.",
    })
      .meta({ status: "done", audience: "internal" })
      .input(noInput)
      .output(deleteImpactSchema)
      .errors(tenantErrors),
  },
  pendingImpact: {
    get: route({
      method: "GET",
      path: "/organization/pending-impact",
      operationId: "getPendingOrganizationImpact",
      tags: ["Organization"],
      summary: 'What "Delete now" removes for an organization pending deletion',
      description:
        "Owner only, as the purge: counts only, with the members by role. A deleted organization is never the active one, so the id comes from the query. 403 for a member who is not an owner, 404 when it is not pending.",
    })
      .meta({ status: "done", audience: "internal" })
      .input(z.object({ organizationId: idSchema }))
      .output(deleteImpactSchema)
      .errors({
        ...sessionErrors,
        FORBIDDEN: errors.FORBIDDEN,
        NOT_FOUND: errors.NOT_FOUND,
        VALIDATION: errors.VALIDATION,
      }),
  },
  delete: route({
    method: "DELETE",
    path: "/organization",
    operationId: "deleteOrganization",
    tags: ["Organization"],
    summary: "Delete the active organization",
    description:
      "Owner only. It disappears at once for every member, its service keys and personal tokens stop working (401, as a revoked key; a session of it still gets 403), its pending invitations are cancelled and its data is purged after the grace period. Every member's session moves to their next organization, if any.",
  })
    .meta({ status: "done", audience: "internal" })
    .input(noInput)
    .output(deleteOrganizationResultSchema)
    .errors({
      ...tenantErrors,
      NOT_FOUND: errors.NOT_FOUND,
      VALIDATION: errors.VALIDATION,
    }),
  restore: route({
    method: "POST",
    path: "/organization/restore",
    operationId: "restoreOrganization",
    tags: ["Organization"],
    summary: "Undo the delete of an organization inside its grace period",
    description:
      "Owner only, as the delete. The organization comes back with its projects, environments and API keys that the delete took; the caller switches to it with `set-active`. 403 for who is not an owner of it, 404 when it is not marked deleted, 409 once the grace period is over or its purge has started.",
  })
    .meta({ status: "done", audience: "internal" })
    .input(restoreOrganizationBodySchema)
    .output(restoreResultSchema)
    .errors({
      ...sessionErrors,
      FORBIDDEN: errors.FORBIDDEN,
      NOT_FOUND: errors.NOT_FOUND,
      CONFLICT: errors.CONFLICT,
      VALIDATION: errors.VALIDATION,
    }),
  purge: route({
    method: "POST",
    path: "/organization/purge",
    operationId: "purgeOrganizationNow",
    tags: ["Organization"],
    summary: "Delete an organization pending deletion now",
    description:
      "Owner only, as the restore: marks it and everything under it to be purged without waiting for the grace period and starts the purge. It cannot be undone. 403 for who is not an owner of it, 404 when it is not marked deleted.",
  })
    .meta({ status: "done", audience: "internal" })
    .input(restoreOrganizationBodySchema)
    .output(purgeNowResultSchema)
    .errors({
      ...sessionErrors,
      FORBIDDEN: errors.FORBIDDEN,
      NOT_FOUND: errors.NOT_FOUND,
      CONFLICT: errors.CONFLICT,
      VALIDATION: errors.VALIDATION,
    }),
  transferOwnership: route({
    method: "POST",
    path: "/organization/transfer-ownership",
    operationId: "transferOrganizationOwnership",
    tags: ["Organization"],
    summary: "Hand the owner role to another member",
    description:
      "Owner only. The caller becomes an admin, in one transaction. 404 when the member is not in the organization, 409 when it is already an owner.",
  })
    .meta({ status: "done", audience: "internal" })
    .input(transferOwnershipSchema)
    .output(z.object({ ok: z.literal(true) }))
    .errors({
      ...tenantErrors,
      NOT_FOUND: errors.NOT_FOUND,
      CONFLICT: errors.CONFLICT,
      VALIDATION: errors.VALIDATION,
    }),
};
