import { ORG_ROLES, ROLE_STATEMENTS } from "./generated/access";

export { ORG_ROLES };

type Statement = typeof ROLE_STATEMENTS.owner;
/** A set of actions per resource, e.g. `{ project: ["read"] }`: what a role must allow. */
export type Permissions = {
  [K in keyof Statement]?: Statement[K][number][];
};

export type OrgRole = (typeof ORG_ROLES)[number];

/**
 * Whether a role holds every action of `want` on every resource. Like the Go core (`Role.Allows`), it is false for an
 * empty request, an unknown resource and a resource with no action.
 */
export function roleAllows(role: OrgRole, want: Permissions): boolean {
  const have: Partial<Record<string, readonly string[]>> =
    ROLE_STATEMENTS[role];
  const entries = Object.entries(want);
  if (entries.length === 0) return false;
  return entries.every(([resource, actions]) => {
    const held = have[resource];
    return (
      held !== undefined &&
      actions !== undefined &&
      actions.length > 0 &&
      actions.every((a) => held.includes(a))
    );
  });
}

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
