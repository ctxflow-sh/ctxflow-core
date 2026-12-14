import { toDeleteResult } from "#shared/purge";
import {
  deletedOrganizationImpact,
  listDeletedOrganizations,
  listDeletedProjects,
} from "../../organizations/organizations.repo";
import * as organizations from "../../organizations/organizations.service";
import { requireSession } from "../../http/require-session";
import { os } from "../base";
import { viaH3 } from "../h3-bridge";
import { permission, session } from "../middleware";

export const orgRouter = {
  invitationPreview: {
    get: os.org.invitationPreview.get.handler(({ input }) =>
      organizations.getInvitationPreview(input.id),
    ),
  },
  account: {
    deleteImpact: os.org.account.deleteImpact
      .use(session())
      .handler(async ({ context }) => {
        const { impact, blocking } = await organizations.getAccountDeleteImpact(
          context.auth.user.id,
        );
        return {
          impact,
          blockedBy: blocking.map((o) => ({
            id: o.id,
            organization: o.name,
            members: o.members,
            others: o.others,
          })),
        };
      }),
  },
  deleted: {
    list: os.org.deleted.list
      .use(session())
      .handler(({ context }) => listDeletedOrganizations(context.auth.user.id)),
    projects: os.org.deleted.projects
      .use(permission({ project: ["delete"] }))
      .handler(({ context }) => listDeletedProjects(context.tenant.tenantId)),
  },
  deleteImpact: {
    get: os.org.deleteImpact.get
      .use(permission({ organization: ["delete"] }))
      .handler(({ context }) =>
        organizations.getOrganizationDeleteImpact(context.tenant),
      ),
  },
  pendingImpact: {
    get: os.org.pendingImpact.get
      .use(session())
      .handler(({ input, context, errors }) =>
        viaH3(errors, () =>
          deletedOrganizationImpact(input.organizationId, context.auth.user.id),
        ),
      ),
  },
  delete: os.org.delete
    .use(permission({ organization: ["delete"] }))
    .handler(async ({ context, errors }) => {
      // 404 when the organization is already marked deleted (double submit, race).
      const { purgeAfter } = await viaH3(errors, () =>
        organizations.deleteOrganization(context.tenant),
      );
      // `deleteOrganization` already moved this session (and every other member's) on.
      const { session: current } = await viaH3(errors, () =>
        requireSession(context.event),
      );
      return {
        ...toDeleteResult(purgeAfter),
        activeOrganizationId: await organizations.getSessionActiveOrganization(
          current.id,
        ),
      };
    }),
  restore: os.org.restore
    .use(session())
    .handler(async ({ input, context, errors }) => {
      // A deleted organization is never the active one; the database checks that the user is an owner.
      await viaH3(errors, () =>
        organizations.restoreOrganization(
          input.organizationId,
          context.auth.user.id,
        ),
      );
      return { restored: true } as const;
    }),
  purge: os.org.purge
    .use(session())
    .handler(async ({ input, context, errors }) => {
      // A deleted organization is never the active one; the database checks that the user is an owner.
      await viaH3(errors, () =>
        organizations.purgeOrganization(
          input.organizationId,
          context.auth.user.id,
        ),
      );
      return { purging: true } as const;
    }),
  transferOwnership: os.org.transferOwnership
    .use(permission({ member: ["update"] }))
    .handler(async ({ input, context }) => {
      await organizations.transferOwnership(context.tenant, input.memberId);
      return { ok: true } as const;
    }),
};
