import type { OrgRole } from "#shared/access";
import { forbidden } from "../errors";

/**
 * Who acts: a signed-in user (a session, or a personal token acting as its owner) or a service key.
 * A service key has no user, so a use case that needs one has to decide what to do with it
 * (`requireUserId`, `auditRef` or `actorUserId`).
 */
export type Actor =
  { kind: "user"; userId: string } | { kind: "service"; tokenId: string };

/** Who is calling and in which tenant: what services and the data layer take instead of a request. */
export interface TenantContext {
  /** Who acts. A service key is an actor of its own, never a user. */
  actor: Actor;
  /** Active organization of the session, or the one of the key: the tenant of every query. Never read from the client. */
  tenantId: string;
  /** Role of the actor in `tenantId`: read from the same snapshot that authorized the request (a user), or the one fixed in the key (a service key). */
  role: OrgRole;
  /** Set for a service key limited to one project: the only project the caller may see or touch. */
  projectId?: string;
}

/** The user id of the actor; FORBIDDEN for a service key (use cases that only a person may do). */
export function requireUserId(ctx: Pick<TenantContext, "actor">): string {
  if (ctx.actor.kind !== "user") {
    throw forbidden("This action needs a signed-in user");
  }
  return ctx.actor.userId;
}

/** The user id of the actor, or null for a service key: for a nullable column that references `user`. */
export function actorUserId(ctx: Pick<TenantContext, "actor">): string | null {
  return ctx.actor.kind === "user" ? ctx.actor.userId : null;
}

/**
 * Who did it, as text, for an audit column with no foreign key: the user id, or `service:<key id>`
 * for a service key (so a trail never loses the author).
 */
export function auditRef(ctx: Pick<TenantContext, "actor">): string {
  return ctx.actor.kind === "user"
    ? ctx.actor.userId
    : `service:${ctx.actor.tokenId}`;
}
