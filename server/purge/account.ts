/**
 * What deleting a user account means for their organizations: an organization where they are
 * the only owner and others are members blocks it (409); one where they are the only member goes
 * with it; any other keeps living. Used by the account delete hooks and the impact route.
 */
import { and, eq, ne, sql } from "drizzle-orm";
import { APIError } from "better-auth/api";
import type { PostgresJsDatabase } from "drizzle-orm/postgres-js";
import { z } from "zod";
import { countByRole, type OrgRole } from "#shared/access";
import type * as schema from "../db/schema";
import { member } from "../db/schema";
import { isLastOwnerViolation } from "../utils/db-errors";
import type { TenantTx } from "../utils/tenant";
import { deleteOrganizationIn } from "./organization";

type Db = PostgresJsDatabase<typeof schema>;

/** The organizations of a user that an account delete touches. */
export interface AccountOrganizations {
  /** Only member: deleted with the account. */
  alone: { id: string; name: string }[];
  /** Only owner, with other members: blocks the delete. */
  blocking: {
    id: string;
    name: string;
    members: number;
    /** The other members by role. */
    others: Partial<Record<OrgRole, number>>;
  }[];
}

const rowSchema = z.object({
  id: z.string(),
  name: z.string(),
  members: z.coerce.number(),
  owners: z.coerce.number(),
  is_owner: z.boolean(),
});

/** Organizations of `userId` (not already marked deleted) sorted into those that go and those that block. */
export async function accountOrganizations(
  db: Db | TenantTx,
  userId: string,
): Promise<AccountOrganizations> {
  const rows = await db.execute(sql`
    select o.id, o.name,
      (select count(*) from member x where x.organization_id = o.id) as members,
      (select count(*) from member x where x.organization_id = o.id
         and 'owner' = any (string_to_array(x.role, ','))) as owners,
      'owner' = any (string_to_array(m.role, ',')) as is_owner
    from member m
    join organization o on o.id = m.organization_id
    where m.user_id = ${userId} and not ctxflow_organization_deleted(o.id)
    order by o.name`);
  const result: AccountOrganizations = { alone: [], blocking: [] };
  for (const raw of rows) {
    const row = rowSchema.parse(raw);
    if (row.members === 1) result.alone.push({ id: row.id, name: row.name });
    else if (row.is_owner && row.owners === 1) {
      result.blocking.push({
        id: row.id,
        name: row.name,
        members: row.members,
        others: await otherMembersByRole(db, row.id, userId),
      });
    }
  }
  return result;
}

/** Members of an organization other than `userId`, by role (the first role of a comma-separated value). */
async function otherMembersByRole(
  db: Db | TenantTx,
  organizationId: string,
  userId: string,
): Promise<Partial<Record<OrgRole, number>>> {
  const rows = await db
    .select({ role: member.role })
    .from(member)
    .where(
      and(eq(member.organizationId, organizationId), ne(member.userId, userId)),
    );
  return countByRole(rows.map((r) => r.role));
}

/** Throws the sole-owner 409 when the account is the only owner of an organization that has other members. */
export function assertAccountDeletable(found: AccountOrganizations): void {
  if (found.blocking.length === 0) return;
  const list = found.blocking
    .map((o) => `${o.name} (${o.members} members)`)
    .join(", ");
  throw new APIError("CONFLICT", {
    message: `You are the only owner of ${list}. Transfer the owner role or delete the organization first.`,
  });
}

/**
 * The sole-owner check and the delete of the organizations the user is alone in (before the user row
 * goes). One transaction: the user's organizations are locked (the order `member_keep_owner` also
 * uses, by id), the sole-owner rule is checked again under the lock, and either every sole-member organization is
 * marked or none. Better Auth deletes the user row afterwards in its own transaction, so a failure
 * there leaves those organizations marked (see README, Members).
 */
export async function prepareAccountDelete(
  db: Db,
  userId: string,
): Promise<void> {
  try {
    await db.transaction(async (tx) => {
      await tx.execute(sql`
        select o.id from organization o
        where o.id in (select m.organization_id from member m where m.user_id = ${userId})
        order by o.id for update`);
      const found = await accountOrganizations(tx, userId);
      assertAccountDeletable(found);
      for (const org of found.alone) {
        await deleteOrganizationIn(tx, org.id, userId);
      }
    });
  } catch (error) {
    if (isLastOwnerViolation(error)) {
      throw new APIError("CONFLICT", {
        message:
          "An organization would be left without an owner. Transfer the owner role or delete the organization first.",
      });
    }
    throw error;
  }
}
