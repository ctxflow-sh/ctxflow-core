import { and, eq, or } from "drizzle-orm";
import { member } from "../../db/schema";
import { transferOwnershipSchema } from "#shared/tenancy";

/**
 * Hands the owner role to another member and makes the caller an admin, in one transaction.
 * Owner only. Better Auth has no endpoint for it (and `update-member-role` twice would leave a
 * window with the wrong roles).
 */
export default defineEventHandler(async (event) => {
  const ctx = await requirePermission(event, { member: ["update"] });
  if (ctx.role !== "owner") {
    throw createError({
      statusCode: 403,
      statusMessage: "Only an owner can transfer ownership",
    });
  }
  const { memberId } = await readValidatedBody(
    event,
    transferOwnershipSchema.parse,
  );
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
      throw createError({ statusCode: 404, statusMessage: "Member not found" });
    }
    if (self.role !== "owner") {
      throw createError({ statusCode: 403, statusMessage: "Forbidden" });
    }
    if (target.role === "owner") {
      throw createError({
        statusCode: 409,
        statusMessage: "That member is already an owner",
      });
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
  return { ok: true };
});
