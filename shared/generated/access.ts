// Generated from the Go core by `make shared-gen` (go/tools/sharedgen): do not edit.

/** Roles in descending privilege order. */
export const ORG_ROLES = ["owner", "admin", "member", "viewer"] as const;

/** What each role allows: the actions per resource. */
export const ROLE_STATEMENTS = {
  owner: {
    apiKey: ["create", "read", "revoke"],
    environment: ["create", "read", "update", "delete"],
    invitation: ["create", "cancel"],
    member: ["create", "update", "delete"],
    organization: ["update", "delete"],
    project: ["create", "read", "update", "delete", "export", "erase"],
    score: ["read", "annotate", "configure"],
  },
  admin: {
    apiKey: ["create", "read", "revoke"],
    environment: ["create", "read", "update", "delete"],
    invitation: ["create", "cancel"],
    member: ["create", "update", "delete"],
    organization: ["update"],
    project: ["create", "read", "update", "delete", "export", "erase"],
    score: ["read", "annotate", "configure"],
  },
  member: {
    apiKey: ["create", "read", "revoke"],
    environment: ["create", "read"],
    invitation: [],
    member: [],
    organization: [],
    project: ["read"],
    score: ["read", "annotate"],
  },
  viewer: {
    apiKey: ["read"],
    environment: ["read"],
    invitation: [],
    member: [],
    organization: [],
    project: ["read"],
    score: ["read"],
  },
} as const;
