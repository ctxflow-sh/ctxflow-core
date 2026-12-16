/** Pure rules of the member changes: who is an owner, who may touch whom, what a role grant means. */
import { parseOrgRole, roles } from "#shared/access";
import { conflict, forbidden } from "../errors";

/** A member of an organization, as the last-owner rules read it. */
export interface MemberRow {
  id: string;
  userId: string;
  role: string;
}

/** The organization endpoints that change who belongs to an organization or with which role. */
export const MEMBER_ENDPOINTS = [
  "/organization/update-member-role",
  "/organization/remove-member",
  "/organization/leave",
] as const;

/** Whether a (comma-separated) role value includes `owner`. */
export const isOwner = (row: { role: string }): boolean =>
  row.role.split(",").includes("owner");

/** Whether the requested role (or roles) includes `owner`. */
export function grantsOwner(role: string | string[] | undefined): boolean {
  return (
    role !== undefined &&
    [role].flat().some((r) => r.split(",").includes("owner"))
  );
}

/** The refusal of a change that would leave the organization without an owner. */
export const lastOwner = () =>
  conflict(
    "The organization needs at least one owner: transfer ownership first.",
  );

/** 403 unless the actor's role may update or remove members. */
export function assertActorMayChangeMembers(
  actor: MemberRow,
  path: string,
): void {
  const actorRole = parseOrgRole(actor.role);
  const permission =
    path === "/organization/remove-member"
      ? { member: ["delete" as const] }
      : { member: ["update" as const] };
  if (actorRole === null || !roles[actorRole].authorize(permission).success) {
    throw forbidden("Forbidden");
  }
}

/** 403 when a non-owner touches an owner or grants `owner`. */
export function assertOnlyOwnerTouchesOwner(
  actorIsOwner: boolean,
  target: MemberRow,
  granting: boolean,
): void {
  if (!actorIsOwner && (isOwner(target) || granting)) {
    throw forbidden("Only an owner can change or remove an owner.");
  }
}

/** Who may create an account: anyone (`open`) or only invited emails and instance admins (`closed`). */
export type SignupMode = "open" | "closed";

/** Code of the error that a refused sign-up ends with (`/login?error=signup_closed`). */
export const SIGNUP_CLOSED_CODE = "signup_closed";

/** `CTXFLOW_SIGNUP`: `open` or `closed`; unset means `closed`. Throws on any other value. */
export function parseSignupMode(value: string | undefined): SignupMode {
  const mode = value?.trim().toLowerCase() ?? "";
  if (mode === "") return "closed";
  if (mode === "open" || mode === "closed") return mode;
  throw new Error(`CTXFLOW_SIGNUP must be "open" or "closed", got "${value}"`);
}

/** A way to sign in that the instance enables with `CTXFLOW_AUTH_METHODS` (Google and GitHub are enabled by their credentials). */
const AUTH_METHODS = ["password", "magic-link"] as const;
export type AuthMethod = (typeof AUTH_METHODS)[number];

/**
 * `CTXFLOW_AUTH_METHODS`: comma-separated list of `password` and `magic-link`, taken as written.
 * Unset or empty means `password`, plus `magic-link` when `mailConfigured` (an instance that has
 * mail keeps its email links). Throws on any other value.
 */
export function parseAuthMethods(
  value: string | undefined,
  mailConfigured: boolean,
): AuthMethod[] {
  const allowed = AUTH_METHODS.map((method) => `"${method}"`).join(", ");
  const names = (value ?? "")
    .split(",")
    .map((name) => name.trim().toLowerCase())
    .filter((name) => name !== "");
  if (names.length === 0) {
    return mailConfigured ? ["password", "magic-link"] : ["password"];
  }
  const methods: AuthMethod[] = [];
  for (const name of names) {
    const method = AUTH_METHODS.find((known) => known === name);
    if (method === undefined) {
      throw new Error(
        `CTXFLOW_AUTH_METHODS must be a comma-separated list of ${allowed}, got "${value}"`,
      );
    }
    if (!methods.includes(method)) methods.push(method);
  }
  return methods;
}

/** Whether a new account may be created: always when open; else for an instance admin, an invited email, or the first user of an empty instance. */
export function signupAllowed(input: {
  mode: SignupMode;
  instanceAdmin: boolean;
  invited: boolean;
  firstUser: boolean;
}): boolean {
  return (
    input.mode === "open" ||
    input.instanceAdmin ||
    input.invited ||
    input.firstUser
  );
}

/**
 * Whether an account may be created with a password, which proves nothing about the email. Only
 * the first admin of an empty instance (an email that `CTXFLOW_INSTANCE_ADMINS` lists) and a person
 * who holds the id of a pending invitation to that email may, whatever `CTXFLOW_SIGNUP` says. An
 * invitation to an email of that list counts only when an instance admin sent it: otherwise anyone
 * who can create an organization could invite a listed address and take it.
 */
export function passwordSignupAllowed(input: {
  passwordEnabled: boolean;
  noUsersYet: boolean;
  listedAdmin: boolean;
  invitationMatches: boolean;
  inviterIsInstanceAdmin: boolean;
}): boolean {
  if (!input.passwordEnabled) return false;
  if (passwordSetupRefusal(input) === null) return true;
  return (
    input.invitationMatches &&
    (!input.listedAdmin || input.inviterIsInstanceAdmin)
  );
}

/** Why the first-admin setup is refused: password sign-in is off, a user exists, or the email is not an instance admin's. */
export type SetupRefusal =
  "password_disabled" | "already_set_up" | "not_instance_admin";

/**
 * What stops the first-admin setup, or `null` when it may go on. The order matters: with password
 * sign-in off the answer is the closed one; then an instance that has a user; then the email.
 */
export function passwordSetupRefusal(input: {
  passwordEnabled: boolean;
  noUsersYet: boolean;
  listedAdmin: boolean;
}): SetupRefusal | null {
  if (!input.passwordEnabled) return "password_disabled";
  if (!input.noUsersYet) return "already_set_up";
  return input.listedAdmin ? null : "not_instance_admin";
}
