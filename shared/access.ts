import { createAccessControl } from "better-auth/plugins/access";
import { defaultStatements } from "better-auth/plugins/organization/access";

/** Resources and actions of the organization-level access model (ADR-004). */
export const statement = {
  ...defaultStatements,
  project: ["create", "read", "update", "delete"],
  environment: ["create", "read", "update", "delete"],
  apiKey: ["create", "read", "revoke"],
  adapter: ["create", "read", "update", "publish"],
} as const;

export const ac = createAccessControl(statement);

/** Roles in descending privilege order. */
export const ORG_ROLES = ["owner", "admin", "member", "viewer"] as const;
export type OrgRole = (typeof ORG_ROLES)[number];

const viewerStatements = {
  organization: [],
  member: [],
  invitation: [],
  project: ["read"],
  environment: ["read"],
  apiKey: ["read"],
  /** Members and viewers see adapters and their versions; only owner and admin change them. */
  adapter: ["read"],
} as const;

/** Full control, including deleting the organization. */
export const owner = ac.newRole({
  organization: ["update", "delete"],
  member: ["create", "update", "delete"],
  invitation: ["create", "cancel"],
  project: ["create", "read", "update", "delete"],
  environment: ["create", "read", "update", "delete"],
  apiKey: ["create", "read", "revoke"],
  adapter: ["create", "read", "update", "publish"],
});

/** Manages members, invitations, projects and environments; cannot delete the org. */
export const admin = ac.newRole({
  organization: ["update"],
  member: ["create", "update", "delete"],
  invitation: ["create", "cancel"],
  project: ["create", "read", "update", "delete"],
  environment: ["create", "read", "update", "delete"],
  apiKey: ["create", "read", "revoke"],
  adapter: ["create", "read", "update", "publish"],
});

/** Reads everything; creates environments and manages API keys. */
export const member = ac.newRole({
  ...viewerStatements,
  environment: ["create", "read"],
  apiKey: ["create", "read", "revoke"],
});

/** Read-only access. */
export const viewer = ac.newRole({ ...viewerStatements });

export const roles = { owner, admin, member, viewer };

/** Narrows a stored role string to a known role, or null. */
export function parseOrgRole(value: string | null | undefined): OrgRole | null {
  return ORG_ROLES.find((r) => r === value) ?? null;
}
