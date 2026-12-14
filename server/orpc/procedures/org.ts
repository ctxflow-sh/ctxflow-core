import { useDb } from "../../utils/db";
import { withTenant, dbOf } from "../../utils/tenant";
import { and, eq, gt, or, sql } from "drizzle-orm";
import {
  invitation,
  member,
  organization,
  session as sessionTable,
} from "../../db/schema";
import { listPendingDeletions } from "../../purge";
import { accountOrganizations } from "../../purge/account";
import {
  deleteImpact,
  membersByRole,
  pendingInvitationCount,
} from "../../purge/impact";
import {
  deleteOrganization,
  listPendingOrganizations,
  pendingOrganizationImpact,
  purgeOrganizationNow,
  restoreOrganization,
} from "../../purge/organization";
import { requireSession } from "../../utils/require-session";
import { toDeleteResult } from "#shared/purge";
import type { DeleteImpact } from "#shared/purge";
import { os } from "../base";
import { viaH3 } from "../h3-bridge";
import { permission, session } from "../middleware";

/** Better Auth ids are long random strings; anything else cannot be an invitation. */
const INVITATION_ID = /^[A-Za-z0-9_-]{16,64}$/;

export const orgRouter = {
  invitationPreview: {
    get: os.org.invitationPreview.get.handler(async ({ input, errors }) => {
      if (!INVITATION_ID.test(input.id)) {
        throw errors.NOT_FOUND({ message: "Invitation not found" });
      }
      const [row] = await useDb()
        .select({ organizationName: organization.name })
        .from(invitation)
        .innerJoin(organization, eq(organization.id, invitation.organizationId))
        .where(
          and(
            eq(invitation.id, input.id),
            eq(invitation.status, "pending"),
            gt(invitation.expiresAt, sql`now()`),
            sql`not ctxflow_organization_deleted(${organization.id})`,
          ),
        );
      if (row === undefined) {
        throw errors.NOT_FOUND({ message: "Invitation not found" });
      }
      return row;
    }),
  },
  account: {
    deleteImpact: os.org.account.deleteImpact
      .use(session())
      .handler(async ({ context }) => {
        const { user } = context.auth;
        const found = await accountOrganizations(useDb(), user.id);
        const total: DeleteImpact = {
          projects: 0,
          environments: 0,
          spans: 0,
          activeApiKeys: 0,
          lastIngestAt: null,
          alsoDeletesOrganizations: found.alone.map((o) => o.name),
        };
        for (const org of found.alone) {
          const impact = await withTenant(
            { tenantId: org.id },
            (uow) => {
              const tx = dbOf(uow);
              return deleteImpact(tx, "organization", { tenantId: org.id });
            },
            { snapshot: true },
          );
          total.projects = (total.projects ?? 0) + (impact.projects ?? 0);
          total.environments =
            (total.environments ?? 0) + (impact.environments ?? 0);
          total.spans += impact.spans;
          total.activeApiKeys += impact.activeApiKeys;
          if (
            impact.lastIngestAt !== null &&
            (total.lastIngestAt === null ||
              impact.lastIngestAt > total.lastIngestAt)
          ) {
            total.lastIngestAt = impact.lastIngestAt;
          }
        }
        return {
          impact: total,
          blockedBy: found.blocking.map((o) => ({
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
      .handler(({ context }) =>
        listPendingOrganizations(useDb(), context.auth.user.id),
      ),
    projects: os.org.deleted.projects
      .use(permission({ project: ["delete"] }))
      .handler(({ context }) =>
        listPendingDeletions("project", context.tenant.tenantId, null),
      ),
  },
  deleteImpact: {
    get: os.org.deleteImpact.get
      .use(permission({ organization: ["delete"] }))
      .handler(({ context }) => {
        const ctx = context.tenant;
        return withTenant(
          ctx,
          async (uow) => {
            const tx = dbOf(uow);
            return {
              ...(await deleteImpact(tx, "organization", {
                tenantId: ctx.tenantId,
              })),
              membersLosingAccess: await membersByRole(tx, ctx.tenantId),
              pendingInvitations: await pendingInvitationCount(
                tx,
                ctx.tenantId,
              ),
            };
          },
          { snapshot: true },
        );
      }),
  },
  pendingImpact: {
    get: os.org.pendingImpact.get
      .use(session())
      .handler(({ input, context, errors }) =>
        viaH3(errors, () =>
          pendingOrganizationImpact(
            useDb(),
            input.organizationId,
            context.auth.user.id,
          ),
        ),
      ),
  },
  delete: os.org.delete
    .use(permission({ organization: ["delete"] }))
    .handler(async ({ context, errors }) => {
      const ctx = context.tenant;
      const db = useDb();
      // 404 when the organization is already marked deleted (double submit, race).
      const { purgeAfter } = await viaH3(errors, () =>
        deleteOrganization(db, ctx.tenantId, ctx.userId),
      );
      // `deleteOrganization` already moved this session (and every other member's) on.
      const { session: current } = await viaH3(errors, () =>
        requireSession(context.event),
      );
      const [moved] = await db
        .select({ activeOrganizationId: sessionTable.activeOrganizationId })
        .from(sessionTable)
        .where(eq(sessionTable.id, current.id));
      return {
        ...toDeleteResult(purgeAfter),
        activeOrganizationId: moved?.activeOrganizationId ?? null,
      };
    }),
  restore: os.org.restore
    .use(session())
    .handler(async ({ input, context, errors }) => {
      // A deleted organization is never the active one; the database checks that the user is an owner.
      await viaH3(errors, () =>
        restoreOrganization(
          useDb(),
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
        purgeOrganizationNow(
          useDb(),
          input.organizationId,
          context.auth.user.id,
        ),
      );
      return { purging: true } as const;
    }),
  transferOwnership: os.org.transferOwnership
    .use(permission({ member: ["update"] }))
    .handler(async ({ input, context, errors }) => {
      const ctx = context.tenant;
      if (ctx.role !== "owner") {
        throw errors.FORBIDDEN({
          message: "Only an owner can transfer ownership",
        });
      }
      const { memberId } = input;
      await useDb().transaction(async (tx) => {
        // Lock both rows so two concurrent requests cannot both succeed.
        const rows = await tx
          .select({ id: member.id, userId: member.userId, role: member.role })
          .from(member)
          .where(
            and(
              eq(member.organizationId, ctx.tenantId),
              or(eq(member.userId, ctx.userId), eq(member.id, memberId)),
            ),
          )
          // Fixed order: opposite transfers between the same two members cannot deadlock.
          .orderBy(member.id)
          .for("update");
        const self = rows.find((r) => r.userId === ctx.userId);
        const target = rows.find((r) => r.id === memberId);
        if (!target || !self || target.id === self.id) {
          throw errors.NOT_FOUND({ message: "Member not found" });
        }
        if (self.role !== "owner") throw errors.FORBIDDEN();
        if (target.role === "owner") {
          throw errors.CONFLICT({ message: "That member is already an owner" });
        }
        await tx
          .update(member)
          .set({ role: "owner" })
          .where(eq(member.id, target.id));
        await tx
          .update(member)
          .set({ role: "admin" })
          .where(eq(member.id, self.id));
      });
      return { ok: true } as const;
    }),
};
