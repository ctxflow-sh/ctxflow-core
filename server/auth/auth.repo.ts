import { drizzleAdapter } from "better-auth/adapters/drizzle";
import { and, asc, count, eq, gt, inArray, isNotNull, sql } from "drizzle-orm";
import type { PostgresJsDatabase } from "drizzle-orm/postgres-js";
import * as schema from "../db/schema";
import { member, session } from "../db/schema";
import { useDb } from "../utils/db";
import type { MemberRow } from "./auth.rules";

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

/** The Drizzle client Better Auth and its hooks run on. */
export type AuthDb = PostgresJsDatabase<typeof schema>;

/** The client of this request, for the Better Auth instance. */
export function authDb(): AuthDb {
  return useDb();
}

/** Better Auth's storage adapter over `db` (it needs the table definitions, which only the data layer imports). */
export function authDatabase(db: AuthDb) {
  return drizzleAdapter(db, { provider: "pg", schema });
}

/** Ids of `ids` that are marked deleted. */
export async function findDeletedOrganizationIds(
  ids: string[],
): Promise<Set<string>> {
  const rows = await useDb()
    .select({ id: schema.organization.id })
    .from(schema.organization)
    .where(
      and(
        inArray(schema.organization.id, ids),
        sql`ctxflow_organization_deleted(${schema.organization.id})`,
      ),
    );
  return new Set(rows.map((r) => r.id));
}

/** Ids of the organizations with one of `slugs`. */
export async function findOrganizationIdsBySlug(
  slugs: string[],
): Promise<string[]> {
  const rows = await useDb()
    .select({ id: schema.organization.id })
    .from(schema.organization)
    .where(inArray(schema.organization.slug, slugs));
  return rows.map((r) => r.id);
}

/** The oldest organization of a user that is not marked deleted; undefined for none. */
export async function findOldestLiveOrganizationId(
  userId: string,
): Promise<string | undefined> {
  const [first] = await useDb()
    .select({ organizationId: schema.member.organizationId })
    .from(schema.member)
    .where(
      and(
        eq(schema.member.userId, userId),
        sql`not ctxflow_organization_deleted(${schema.member.organizationId})`,
      ),
    )
    .orderBy(asc(schema.member.createdAt))
    .limit(1);
  return first?.organizationId;
}

/** The members of an organization: id, user and role. */
export function listOrganizationMembers(
  organizationId: string,
): Promise<MemberRow[]> {
  return useDb()
    .select({
      id: schema.member.id,
      userId: schema.member.userId,
      role: schema.member.role,
    })
    .from(schema.member)
    .where(eq(schema.member.organizationId, organizationId));
}

/** The id of the user with `email` (compared as given), undefined for none. */
export async function findUserIdByEmail(
  email: string,
): Promise<string | undefined> {
  const [user] = await useDb()
    .select({ id: schema.user.id })
    .from(schema.user)
    .where(eq(schema.user.email, email));
  return user?.id;
}

/** Who sent an invitation: the email and whether it is verified (what the instance-admin check reads). */
export interface Inviter {
  email: string;
  emailVerified: boolean;
}

/**
 * The inviter of a pending, unexpired invitation sent to `email` (case-insensitive); with `id`, of
 * that very invitation (the id is the proof). Undefined when there is none.
 */
export async function findPendingInvitationInviter(
  email: string,
  id?: string,
): Promise<Inviter | undefined> {
  const [row] = await useDb()
    .select({
      email: schema.user.email,
      emailVerified: schema.user.emailVerified,
    })
    .from(schema.invitation)
    .innerJoin(schema.user, eq(schema.user.id, schema.invitation.inviterId))
    .where(
      and(
        eq(sql`lower(${schema.invitation.email})`, email.toLowerCase()),
        eq(schema.invitation.status, "pending"),
        gt(schema.invitation.expiresAt, new Date()),
        id === undefined ? undefined : eq(schema.invitation.id, id),
      ),
    )
    .limit(1);
  return row;
}

/** Whether a pending, unexpired invitation was sent to `email` (case-insensitive). */
export async function hasPendingInvitation(email: string): Promise<boolean> {
  return (await findPendingInvitationInviter(email)) !== undefined;
}

/** Whether no user exists yet (a fresh instance). */
export async function noUsersYet(): Promise<boolean> {
  const [row] = await useDb()
    .select({ id: schema.user.id })
    .from(schema.user)
    .limit(1);
  return row === undefined;
}

/** The number of members of an organization. */
export async function countMembers(organizationId: string): Promise<number> {
  const [row] = await useDb()
    .select({ n: count() })
    .from(schema.member)
    .where(eq(schema.member.organizationId, organizationId));
  return row?.n ?? 0;
}

/** The number of invitations of an organization that are pending and not expired. */
export async function countPendingInvitations(
  organizationId: string,
): Promise<number> {
  const [row] = await useDb()
    .select({ n: count() })
    .from(schema.invitation)
    .where(
      and(
        eq(schema.invitation.organizationId, organizationId),
        eq(schema.invitation.status, "pending"),
        gt(schema.invitation.expiresAt, new Date()),
      ),
    );
  return row?.n ?? 0;
}

/** Whether the user has a password (a credential account with one set). */
export async function hasPassword(userId: string): Promise<boolean> {
  const [row] = await useDb()
    .select({ id: schema.account.id })
    .from(schema.account)
    .where(
      and(
        eq(schema.account.userId, userId),
        eq(schema.account.providerId, "credential"),
        isNotNull(schema.account.password),
      ),
    )
    .limit(1);
  return row !== undefined;
}
