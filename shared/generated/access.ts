// Generated from the Go core by `make shared-gen` (go/tools/sharedgen): do not edit.

/** Roles in descending privilege order. */
export const ORG_ROLES = ["owner", "admin", "member", "viewer"] as const;

const ADMIN_STATEMENTS = {
  alertRule: ["read", "silence", "configure"],
  apiKey: ["create", "read", "revoke"],
  auditLog: ["read"],
  environment: ["create", "read", "update", "delete"],
  evaluator: ["read", "run", "configure"],
  invitation: ["create", "cancel"],
  llmConnection: ["read", "configure"],
  member: ["create", "update", "delete"],
  modelPrice: ["read", "configure"],
  organization: ["update"],
  project: ["create", "read", "update", "delete", "export", "erase"],
  prompt: ["read", "create", "publish"],
  score: ["read", "annotate", "configure"],
} as const;

/** What each role allows: the actions per resource. */
export const ROLE_STATEMENTS = {
  owner: {
    ...ADMIN_STATEMENTS,
    organization: ["update", "delete"],
  },
  admin: ADMIN_STATEMENTS,
  member: {
    alertRule: ["read", "silence"],
    apiKey: ["create", "read", "revoke"],
    auditLog: [],
    environment: ["create", "read"],
    evaluator: ["read", "run"],
    invitation: [],
    llmConnection: ["read"],
    member: [],
    modelPrice: ["read"],
    organization: [],
    project: ["read"],
    prompt: ["read", "create"],
    score: ["read", "annotate"],
  },
  viewer: {
    alertRule: ["read"],
    apiKey: ["read"],
    auditLog: [],
    environment: ["read"],
    evaluator: ["read"],
    invitation: [],
    llmConnection: ["read"],
    member: [],
    modelPrice: ["read"],
    organization: [],
    project: ["read"],
    prompt: ["read"],
    score: ["read"],
  },
} as const;
