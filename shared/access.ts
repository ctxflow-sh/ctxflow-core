import { createAccessControl } from "better-auth/plugins/access";

import { ORG_ROLES, ROLE_STATEMENTS } from "./generated/access";

export { ORG_ROLES };

/** The better-auth access control of the organization roles. The matrix comes from the Go core (`go/internal/auth/rules.go`); the owner holds every action. */
export const ac = createAccessControl(ROLE_STATEMENTS.owner);

type Statement = typeof ROLE_STATEMENTS.owner;
/** A set of actions per resource, e.g. `{ project: ["read"] }`: what a role must allow. */
export type Permissions = {
  [K in keyof Statement]?: Statement[K][number][];
};

export type OrgRole = (typeof ORG_ROLES)[number];

export const roles = {
  owner: ac.newRole(ROLE_STATEMENTS.owner),
  admin: ac.newRole(ROLE_STATEMENTS.admin),
  member: ac.newRole(ROLE_STATEMENTS.member),
  viewer: ac.newRole(ROLE_STATEMENTS.viewer),
};

/**
 * One-line summary of what each role allows, for role selectors. Keep in step with the matrix of the Go core:
 * owner = admin + `organization:delete`; admin = member/invitation/project/environment/apiKey management;
 * member = project read, environment create/read, apiKey create/read/revoke; viewer = read only.
 */
export const ROLE_DESCRIPTIONS: Record<OrgRole, string> = {
  owner:
    "Everything an admin can do, plus deleting or restoring the organization, transferring ownership and managing other owners.",
  admin:
    "Manages members (except owners), invitations, projects, environments and API keys. Cannot delete the organization.",
  member:
    "Reads projects, creates environments and manages API keys. Cannot manage members.",
  viewer: "Read-only access to projects, environments and API keys.",
};

/** Narrows a stored role string to a known role, or null. */
export function parseOrgRole(value: string | null | undefined): OrgRole | null {
  return ORG_ROLES.find((r) => r === value) ?? null;
}
