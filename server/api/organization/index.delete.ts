import { PURGE_GRACE_DAYS, type DeleteOrganizationResult } from "#shared/purge";
import { eq } from "drizzle-orm";
import { session } from "../../db/schema";
import { deleteOrganization } from "../../purge/organization";

/**
 * Deletes the active organization (owner only): it disappears at once for every member, its API
 * keys stop working (401), its pending invitations are cancelled (R5) and its data is purged after
 * the grace period (ADR-021). Every member's session moves to their next organization, if any.
 * Better Auth's own organization delete is disabled so this is the only path.
 */
export default defineEventHandler(
  async (event): Promise<DeleteOrganizationResult> => {
    const ctx = await requirePermission(event, { organization: ["delete"] });
    const db = useDb();
    const { purgeAfter } = await deleteOrganization(
      db,
      ctx.tenantId,
      ctx.userId,
    );
    // `deleteOrganization` already moved this session (and every other member's) on.
    const { session: current } = await requireSession(event);
    const [moved] = await db
      .select({ activeOrganizationId: session.activeOrganizationId })
      .from(session)
      .where(eq(session.id, current.id));
    const activeOrganizationId = moved?.activeOrganizationId ?? null;
    return {
      purgeAfter: purgeAfter.toISOString(),
      graceDays: PURGE_GRACE_DAYS,
      activeOrganizationId,
    };
  },
);
