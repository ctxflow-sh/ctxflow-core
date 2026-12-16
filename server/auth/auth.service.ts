/**
 * Checks that Better Auth's hooks run: organizations marked deleted, the last-owner and admin-owner
 * rules, and the `members.max` limit. They throw `DomainError`; `server/http/auth-hooks.ts` turns
 * the ones Better Auth must answer itself into its own errors.
 */
import { checkLimit, entitlementsFor } from "../entitlements/resolve";
import {
  alreadySetUp,
  forbidden,
  notInstanceAdmin,
  signupClosed,
} from "../errors";
import { assertAccountDeletable } from "../purge/purge.rules";
import { accountOrganizations } from "../purge/purge.service";
import * as repo from "./auth.repo";
import {
  assertActorMayChangeMembers,
  assertOnlyOwnerTouchesOwner,
  grantsOwner,
  isOwner,
  lastOwner,
  passwordSetupRefusal,
  passwordSignupAllowed,
  signupAllowed,
  type MemberRow,
  type SignupMode,
} from "./auth.rules";

/** Where a request points at organizations: ids and slugs of its body and query. */
export interface OrganizationRefs {
  ids: string[];
  slugs: string[];
}

/**
 * 403 when an organization endpoint points at an organization marked deleted: by id or slug or,
 * with neither, the session's active one (`activeOrganizationId` is only called then). A request
 * that names both is refused if either points at a marked organization.
 */
export async function assertOrganizationsLive(
  refs: OrganizationRefs,
  activeOrganizationId: () => Promise<string | undefined>,
): Promise<void> {
  const ids = [...refs.ids];
  if (refs.slugs.length > 0) {
    ids.push(...(await repo.findOrganizationIdsBySlug(refs.slugs)));
  }
  if (ids.length === 0) {
    const active = await activeOrganizationId();
    if (active) ids.push(active);
  }
  if (ids.length === 0) return;
  if ((await repo.findDeletedOrganizationIds(ids)).size > 0) {
    throw forbidden("This organization was deleted.");
  }
}

/** Throws the sole-owner 409 when the user is the only owner of an organization that has other members. */
export async function assertUserAccountDeletable(
  userId: string,
): Promise<void> {
  assertAccountDeletable(await accountOrganizations(userId));
}

/** A change to the members of an organization, as the request states it. */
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

/**
 * Enforces the last-owner and admin-owner rules before Better Auth runs its own checks (which answer 400 or 401, not the
 * 403 and 409 of the spec). Throws 403 when an admin touches an owner or grants `owner`, and 409
 * when the change would leave the organization without an owner. Anything it does not recognise
 * (unknown member, no membership) is left to Better Auth.
 */
export async function assertMemberChangeAllowed(
  change: MemberChange,
): Promise<void> {
  const members = await repo.listOrganizationMembers(change.organizationId);
  const actor = members.find((m) => m.userId === change.actorUserId);
  if (!actor) return;
  const ownerCount = members.filter(isOwner).length;
  const actorIsOwner = isOwner(actor);

  if (change.path === "/organization/leave") {
    if (actorIsOwner && ownerCount <= 1) throw lastOwner();
    return;
  }

  const target = await findTarget(
    members,
    change.memberIdOrEmail || change.memberId,
  );
  if (!target) return;

  assertActorMayChangeMembers(actor, change.path);
  const granting = grantsOwner(change.role);
  assertOnlyOwnerTouchesOwner(actorIsOwner, target, granting);
  const keepsOwner =
    change.path === "/organization/update-member-role" && granting;
  if (isOwner(target) && !keepsOwner && ownerCount <= 1) throw lastOwner();
}

/** The member of `members` that `idOrEmail` (a member id or an email) points at. */
async function findTarget(
  members: MemberRow[],
  idOrEmail: string | undefined,
): Promise<MemberRow | undefined> {
  const byId = members.find((m) => m.id === idOrEmail);
  if (byId || !idOrEmail?.includes("@")) return byId;
  const userId = await repo.findUserIdByEmail(idOrEmail.toLowerCase());
  return members.find((m) => m.userId === userId);
}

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
  organizationId: string,
  options: { withPending: boolean },
): Promise<void> {
  const entitlements = await entitlementsFor(organizationId);
  // No limit, no query.
  if (entitlements.limits["members.max"] === undefined) return;
  let used = await repo.countMembers(organizationId);
  if (options.withPending) {
    used += await repo.countPendingInvitations(organizationId);
  }
  checkLimit(entitlements, "members.max", used);
}

/**
 * Whether a new account may be created for `email`. With sign-up closed only an instance admin, an
 * invited email or the first user of an empty instance (who has no one to invite them) may.
 * `instanceAdmin` is decided by the caller (the list in `CTXFLOW_INSTANCE_ADMINS`).
 */
export async function isSignupAllowed(
  mode: SignupMode,
  email: string,
  instanceAdmin: boolean,
): Promise<boolean> {
  if (mode === "open" || instanceAdmin) return true;
  return signupAllowed({
    mode,
    instanceAdmin,
    invited: await repo.hasPendingInvitation(email),
    firstUser: await repo.noUsersYet(),
  });
}

/**
 * Whether an account may be created with a password (see `passwordSignupAllowed`): the first admin
 * of an empty instance, or the holder of the id of a pending invitation to `email` (to an instance
 * admin's email only when an instance admin sent it). The caller states whether password sign-in is
 * enabled and decides who is an instance admin (`CTXFLOW_INSTANCE_ADMINS`).
 */
export async function isPasswordSignupAllowed(input: {
  email: string;
  invitationId: string | undefined;
  passwordEnabled: boolean;
  isInstanceAdmin: (user: { email: string; emailVerified: boolean }) => boolean;
}): Promise<boolean> {
  if (!input.passwordEnabled) return false;
  const listedAdmin = input.isInstanceAdmin({
    email: input.email,
    emailVerified: true,
  });
  const inviter =
    input.invitationId === undefined
      ? undefined
      : await repo.findPendingInvitationInviter(
          input.email,
          input.invitationId,
        );
  return passwordSignupAllowed({
    passwordEnabled: true,
    listedAdmin,
    noUsersYet: listedAdmin ? await repo.noUsersYet() : false,
    invitationMatches: inviter !== undefined,
    inviterIsInstanceAdmin:
      inviter !== undefined && input.isInstanceAdmin(inviter),
  });
}

/**
 * Throws why the first-admin setup of `email` is refused, or returns when it may go on. Only the
 * setup says why: it is reachable while the instance has no user (nothing to enumerate), and whether
 * the instance is set up is public. The user-create hook still asks `isPasswordSignupAllowed`.
 */
export async function assertSetupAllowed(input: {
  email: string;
  passwordEnabled: boolean;
  isInstanceAdmin: (user: { email: string; emailVerified: boolean }) => boolean;
}): Promise<void> {
  const refusal = passwordSetupRefusal({
    passwordEnabled: input.passwordEnabled,
    noUsersYet: input.passwordEnabled ? await repo.noUsersYet() : false,
    listedAdmin: input.isInstanceAdmin({
      email: input.email,
      emailVerified: true,
    }),
  });
  if (refusal === "password_disabled") throw signupClosed();
  if (refusal === "already_set_up") throw alreadySetUp();
  if (refusal === "not_instance_admin") throw notInstanceAdmin();
}

/** Whether the instance has no user yet (it waits for its first admin). */
export function instanceHasNoUsers(): Promise<boolean> {
  return repo.noUsersYet();
}

/** Whether the user has a password. */
export function userHasPassword(userId: string): Promise<boolean> {
  return repo.hasPassword(userId);
}
