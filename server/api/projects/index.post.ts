import {
  createProjectSchema,
  DEFAULT_ENVIRONMENTS,
  DEFAULT_TEXT_RETENTION_DAYS,
} from "#shared/tenancy";
import { slugify } from "#shared/slug";
import { eq, sql } from "drizzle-orm";
import { z } from "zod";
import { environment, organization, project } from "../../db/schema";
import {
  capToLimit,
  checkLimit,
  getEntitlements,
} from "../../entitlements/resolve";
import { serializeByLimit } from "../../limits/serialize";

const markerRow = z.object({ deleted: z.boolean() });
const projectCount = z.object({ count: z.number().int() });

/** Creates a project with the default environments in the active organization; 409 `limit_reached` at `projects.max`. */
export default defineEventHandler(async (event) => {
  const ctx = await requirePermission(event, {
    project: ["create"],
  });
  const { name } = await readValidatedBody(event, createProjectSchema.parse);
  const slug = slugify(name);
  if (slug === "") {
    throw createError({ statusCode: 400, statusMessage: "Invalid name" });
  }
  const entitlements = await getEntitlements(event);
  try {
    return await withTenant(ctx, async (tx) => {
      // Share-lock the organization row: deleting the organization takes it `FOR UPDATE` before it
      // marks the projects, so a project created now is either marked with the rest or refused.
      await tx
        .select({ id: organization.id })
        .from(organization)
        .where(eq(organization.id, ctx.tenantId))
        .for("share");
      const [row] = await tx.execute(
        sql`select ctxflow_organization_deleted(${ctx.tenantId}) as deleted`,
      );
      if (markerRow.parse(row).deleted) {
        throw createError({
          statusCode: 403,
          statusMessage: "This organization was deleted",
        });
      }
      // Existing projects stay when the limit is lowered; only a new one is refused. Concurrent
      // creations are serialized so that they cannot all read the same count. Projects in their
      // grace period after a delete count too (the row policy hides them from the select), so a
      // restore never takes the organization over the limit.
      await serializeByLimit(tx, entitlements, "projects.max", ctx.tenantId);
      // One statement, so the live and the pending counts read the same snapshot: a restore or a
      // delete that commits in between cannot be missed or counted twice.
      const [used] = await tx.execute(
        sql`select (select count(*) from ${project} where tenant_id = ${ctx.tenantId} and deleted_at is null)::int
          + (select count(*) from ctxflow_pending_deletions('project', ${ctx.tenantId}, null))::int as count`,
      );
      checkLimit(entitlements, "projects.max", projectCount.parse(used).count);
      const [created] = await tx
        .insert(project)
        .values({
          id: crypto.randomUUID(),
          tenantId: ctx.tenantId,
          name,
          slug,
          textRetentionDays: capToLimit(
            entitlements,
            "retention.max_days",
            DEFAULT_TEXT_RETENTION_DAYS,
          ),
        })
        .returning();
      if (!created) throw new Error("project insert returned no row");
      // One statement gives every row the same `now()`: a distinct creation time per environment
      // keeps the listing (ordered by creation) in the order of `DEFAULT_ENVIRONMENTS`.
      const base = Date.now();
      const ledgerRetentionDays = capToLimit(
        entitlements,
        "retention.max_days",
        defaultLedgerRetentionDays(),
      );
      await tx.insert(environment).values(
        DEFAULT_ENVIRONMENTS.map((env, index) => ({
          id: crypto.randomUUID(),
          tenantId: ctx.tenantId,
          projectId: created.id,
          createdAt: new Date(base + index),
          ledgerRetentionDays,
          ...env,
        })),
      );
      return created;
    });
  } catch (error) {
    if (isUniqueViolation(error)) {
      throw createError({
        statusCode: 409,
        statusMessage: "A project with this name already exists",
      });
    }
    throw error;
  }
});
