import { eq } from "drizzle-orm";
import type { PostgresJsDatabase } from "drizzle-orm/postgres-js";
import { APIError } from "better-auth/api";
import * as schema from "../db/schema";
import { parseOrgRole, roles } from "#shared/access";

type Db = PostgresJsDatabase<typeof schema>;

/** The organization endpoints that change who belongs to an organization or with which role. */
export const MEMBER_ENDPOINTS = [
  "/organization/update-member-role",
  "/organization/remove-member",
  "/organization/leave",
] as const;

export interface MemberChange {
  path: string;
  /** User making the request. */
  actorUserId: string;
  /** Organization of the request body, else the session's active one. */
  organizationId: string;
  /** `update-member-role`: the member id. */
  memberId?: string;
  /** `remove-member`: a member id or an email. */
  memberIdOrEmail?: string;
  /** `update-member-role`: the role (or roles) to set. */
  role?: string | string[];
}

interface Row {
  id: string;
  userId: string;
  role: string;
}

const isOwner = (row: Row): boolean => row.role.split(",").includes("owner");

/**
 * Enforces the last-owner and admin-owner rules before Better Auth runs its own checks (which answer 400 or 401, not the
 * 403 and 409 of the spec). Throws 403 when an admin touches an owner or grants `owner`, and 409
 * when the change would leave the organization without an owner. Anything it does not recognise
 * (unknown member, no membership) is left to Better Auth.
 */
export async function assertMemberChangeAllowed(
  db: Db,
  change: MemberChange,
): Promise<void> {
  const members: Row[] = await db
    .select({
      id: schema.member.id,
      userId: schema.member.userId,
      role: schema.member.role,
    })
    .from(schema.member)
    .where(eq(schema.member.organizationId, change.organizationId));
  const actor = members.find((m) => m.userId === change.actorUserId);
  if (!actor) return;
  const ownerCount = members.filter(isOwner).length;
  const actorIsOwner = isOwner(actor);

  if (change.path === "/organization/leave") {
    if (actorIsOwner && ownerCount <= 1) throw lastOwner();
    return;
  }

  const target = await findTarget(
    db,
    members,
    change.memberIdOrEmail || change.memberId,
  );
  if (!target) return;

  const actorRole = parseOrgRole(actor.role);
  const permission =
    change.path === "/organization/remove-member"
      ? { member: ["delete" as const] }
      : { member: ["update" as const] };
  if (actorRole === null || !roles[actorRole].authorize(permission).success) {
    throw new APIError("FORBIDDEN", { message: "Forbidden" });
  }

  const granting =
    change.role !== undefined &&
    [change.role].flat().some((r) => r.split(",").includes("owner"));
  if (!actorIsOwner && (isOwner(target) || granting)) {
    throw new APIError("FORBIDDEN", {
      message: "Only an owner can change or remove an owner.",
    });
  }
  const keepsOwner =
    change.path === "/organization/update-member-role" && granting;
  if (isOwner(target) && !keepsOwner && ownerCount <= 1) throw lastOwner();
}

/** The member of `members` that `idOrEmail` (a member id or an email) points at. */
async function findTarget(
  db: Db,
  members: Row[],
  idOrEmail: string | undefined,
): Promise<Row | undefined> {
  const byId = members.find((m) => m.id === idOrEmail);
  if (byId || !idOrEmail?.includes("@")) return byId;
  const [user] = await db
    .select({ id: schema.user.id })
    .from(schema.user)
    .where(eq(schema.user.email, idOrEmail.toLowerCase()));
  return members.find((m) => m.userId === user?.id);
}

function lastOwner(): APIError {
  return new APIError("CONFLICT", {
    message:
      "The organization needs at least one owner: transfer ownership first.",
  });
}
