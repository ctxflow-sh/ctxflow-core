import { and, eq, sql } from "drizzle-orm";
import { member, session } from "../db/schema";
import { useDb } from "../utils/db";

/** The role of a user in an organization and whether the organization was deleted; undefined when not a member. */
export async function findMembership(
  userId: string,
  organizationId: string,
): Promise<{ role: string; deleted: boolean } | undefined> {
  const [row] = await useDb()
    .select({
      role: member.role,
      deleted: sql<boolean>`ctxflow_organization_deleted(${member.organizationId})`,
    })
    .from(member)
    .where(
      and(eq(member.userId, userId), eq(member.organizationId, organizationId)),
    );
  return row;
}

/** Clears the active organization of a session, only while it still is `organizationId`. */
export async function clearActiveOrganization(
  sessionId: string,
  organizationId: string,
): Promise<void> {
  await useDb()
    .update(session)
    .set({ activeOrganizationId: null })
    .where(
      and(
        eq(session.id, sessionId),
        eq(session.activeOrganizationId, organizationId),
      ),
    );
}
