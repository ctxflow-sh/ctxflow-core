import { and, count, eq, gt } from "drizzle-orm";
import type { PostgresJsDatabase } from "drizzle-orm/postgres-js";
import * as schema from "../db/schema";
import { checkLimit, orgEntitlements } from "../entitlements/resolve";

type Db = PostgresJsDatabase<typeof schema>;

/**
 * Throws 409 `limit_reached` when one more member would pass `members.max` of the organization.
 * Members who already exist stay when the limit is lowered; only a new one is refused. An invitation
 * holds a seat while it is pending (and not expired), so `withPending` counts it: set it when an
 * invitation is created, and leave it off when one is accepted (that seat is already held).
 * Known overshoot: Better Auth runs this hook outside the transaction of the insert, so concurrent
 * invitations can pass it together; the excess is at most the concurrency of invitations (the
 * invite endpoint is rate limited per client).
 */
export async function assertMemberRoom(
  db: Db,
  organizationId: string,
  options: { withPending: boolean },
): Promise<void> {
  const entitlements = await orgEntitlements(organizationId);
  // No limit, no query.
  if (entitlements.limits["members.max"] === undefined) return;
  const [members] = await db
    .select({ n: count() })
    .from(schema.member)
    .where(eq(schema.member.organizationId, organizationId));
  let used = members?.n ?? 0;
  if (options.withPending) {
    const [pending] = await db
      .select({ n: count() })
      .from(schema.invitation)
      .where(
        and(
          eq(schema.invitation.organizationId, organizationId),
          eq(schema.invitation.status, "pending"),
          gt(schema.invitation.expiresAt, new Date()),
        ),
      );
    used += pending?.n ?? 0;
  }
  checkLimit(entitlements, "members.max", used);
}
