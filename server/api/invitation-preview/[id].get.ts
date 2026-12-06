import { and, eq, gt, sql } from "drizzle-orm";
import { invitation, organization } from "../../db/schema";

/** Better Auth ids are long random strings; anything else cannot be an invitation. */
const INVITATION_ID = /^[A-Za-z0-9_-]{16,64}$/;

/**
 * The name of the organization of a pending, unexpired invitation, for the sign-in page of a user who
 * opened an invitation link and has no session yet. Public, so it returns the name and nothing else (no
 * email, role or inviter). The id is the secret; every miss (bad shape, unknown, expired, answered,
 * organization deleted) is the same 404.
 */
export default defineEventHandler(
  async (event): Promise<{ organizationName: string }> => {
    const id = getRouterParam(event, "id") ?? "";
    const notFound = createError({
      statusCode: 404,
      statusMessage: "Invitation not found",
    });
    setResponseHeader(event, "Cache-Control", "no-store");
    if (!INVITATION_ID.test(id)) throw notFound;
    const [row] = await useDb()
      .select({ organizationName: organization.name })
      .from(invitation)
      .innerJoin(organization, eq(organization.id, invitation.organizationId))
      .where(
        and(
          eq(invitation.id, id),
          eq(invitation.status, "pending"),
          gt(invitation.expiresAt, sql`now()`),
          sql`not ctxflow_organization_deleted(${organization.id})`,
        ),
      );
    if (row === undefined) throw notFound;
    return row;
  },
);
