import { createAccessControl } from "better-auth/plugins/access";
import { defaultStatements } from "better-auth/plugins/organization/access";

/** Resources and actions of the organization-level access model (ADR-004). */
export const statement = {
  ...defaultStatements,
  project: ["create", "read", "update", "delete", "export", "erase"],
  environment: ["create", "read", "update", "delete"],
  apiKey: ["create", "read", "revoke"],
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
} as const;

/** What an admin may do; the owner adds deleting the organization. */
const adminStatements = {
  organization: ["update"],
  member: ["create", "update", "delete"],
  invitation: ["create", "cancel"],
  project: ["create", "read", "update", "delete", "export", "erase"],
  environment: ["create", "read", "update", "delete"],
  apiKey: ["create", "read", "revoke"],
} as const;

/** Full control, including deleting the organization. */
const owner = ac.newRole({
  ...adminStatements,
  organization: ["update", "delete"],
});

/** Manages members, invitations, projects and environments; cannot delete the org. */
const admin = ac.newRole({ ...adminStatements });

/** Reads everything; creates environments and manages API keys. */
const member = ac.newRole({
  ...viewerStatements,
  environment: ["create", "read"],
  apiKey: ["create", "read", "revoke"],
});

/** Read-only access. */
const viewer = ac.newRole({ ...viewerStatements });

export const roles = { owner, admin, member, viewer };

/** Narrows a stored role string to a known role, or null. */
export function parseOrgRole(value: string | null | undefined): OrgRole | null {
  return ORG_ROLES.find((r) => r === value) ?? null;
}

/** Counts role values (a stored role may be comma-separated: its first role counts) by role. */
export function countByRole(
  values: readonly string[],
): Partial<Record<OrgRole, number>> {
  const counts: Partial<Record<OrgRole, number>> = {};
  for (const value of values) {
    const role = parseOrgRole(value.split(",")[0]);
    if (role !== null) counts[role] = (counts[role] ?? 0) + 1;
  }
  return counts;
}
