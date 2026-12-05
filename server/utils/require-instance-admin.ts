import { and, eq } from "drizzle-orm";
import type { H3Event } from "h3";
import { member } from "../db/schema";

/**
 * Throws 401 without a session and 403 unless the user manages the license of the instance. Today that
 * is the owner of any org.
 * TODO(T5): replace with the instance-admin rule (CTXFLOW_INSTANCE_ADMINS; without it, the owner of the first org).
 */
export async function requireInstanceAdmin(event: H3Event): Promise<void> {
  const { user } = await requireSession(event);
  const [owner] = await useDb()
    .select({ id: member.id })
    .from(member)
    .where(and(eq(member.userId, user.id), eq(member.role, "owner")))
    .limit(1);
  if (!owner) {
    throw createError({ statusCode: 403, statusMessage: "Forbidden" });
  }
}
