import { createAccessControl } from "better-auth/plugins/access";
import { defaultStatements } from "better-auth/plugins/organization/access";

/** Resources and actions of the organization-level access model (ADR-004). */
export const statement = {
  ...defaultStatements,
  project: ["create", "read", "update", "delete"],
  environment: ["create", "read", "update", "delete"],
} as const;

export const ac = createAccessControl(statement);

const read = {
  organization: [],
  member: [],
  invitation: [],
  project: ["read"],
  environment: ["read"],
} as const;

/** Full control, including deleting the organization. */
export const owner = ac.newRole({
  organization: ["update", "delete"],
  member: ["create", "update", "delete"],
  invitation: ["create", "cancel"],
  project: ["create", "read", "update", "delete"],
  environment: ["create", "read", "update", "delete"],
});

/** Manages members, invitations, projects and environments; cannot delete the org. */
export const admin = ac.newRole({
  organization: ["update"],
  member: ["create", "update", "delete"],
  invitation: ["create", "cancel"],
  project: ["create", "read", "update", "delete"],
  environment: ["create", "read", "update", "delete"],
});

/** Read-only access to projects and environments. */
export const member = ac.newRole({ ...read });

/** Same read-only access as `member`; kept separate so it can diverge later. */
export const viewer = ac.newRole({ ...read });

export const roles = { owner, admin, member, viewer };

export type OrgRole = keyof typeof roles;
export const ORG_ROLES = Object.keys(roles) as OrgRole[];
