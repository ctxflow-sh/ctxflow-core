// SPDX-License-Identifier: LicenseRef-ctxflow-SUL
/** How the audit log reads: one sentence per change, its short diff, and the filters of the list. */
import type {
  AuditChange,
  AuditEvent,
  ListAuditEventsData,
} from "@/generated/api/types.gen";
import { camelToWords } from "@/lib/words";

type TargetType = NonNullable<
  NonNullable<ListAuditEventsData["query"]>["targetType"]
>[number];

/** The groups of the What filter and the target types each one takes. */
export const AUDIT_GROUPS: ReadonlyArray<{
  id: string;
  label: string;
  targetType: TargetType[];
}> = [
  {
    id: "members",
    label: "Members and roles",
    targetType: ["organization", "member", "invitation"],
  },
  {
    id: "keys",
    label: "Keys and tokens",
    targetType: ["api_key", "service_key", "personal_token"],
  },
  {
    id: "settings",
    label: "Settings",
    targetType: [
      "project",
      "environment",
      "score_field",
      "evaluator",
      "prompt",
      "model_price",
    ],
  },
  {
    id: "alerts",
    label: "Alerts",
    targetType: ["alert_rule", "alert_channel"],
  },
  { id: "models", label: "Model connections", targetType: ["llm_connection"] },
  { id: "erasure", label: "Data erasure", targetType: ["erasure"] },
];

/** What a target type is called in a sentence. */
const NOUNS: Readonly<Record<string, string>> = {
  organization: "organization",
  member: "member",
  invitation: "invitation",
  project: "project",
  environment: "environment",
  api_key: "API key",
  service_key: "service key",
  personal_token: "personal token",
  alert_rule: "alert rule",
  alert_channel: "alert channel",
  llm_connection: "model connection",
  model_price: "model price",
  score_field: "score field",
  evaluator: "evaluator",
  prompt: "prompt",
  erasure: "end-user data erasure",
};

/** The verb of an action (the part after the dot), before the noun and the name. */
const VERBS: Readonly<Record<string, string>> = {
  created: "Created",
  updated: "Updated",
  deleted: "Deleted",
  restored: "Restored",
  renamed: "Renamed",
  settings_updated: "Changed settings of",
  purge_requested: "Requested the purge of",
  revoked: "Revoked",
  rotated: "Rotated",
  secret_rotated: "Rotated the secret of",
  replaced: "Replaced",
  archived: "Archived",
  published: "Published",
  requested: "Requested",
  cancelled: "Cancelled",
  default_model_set: "Set the default model of",
};

/** Actions whose sentence is not verb, noun and name; `%` stands for the name. */
const SENTENCES: Readonly<Record<string, string>> = {
  "organization.ownership_transferred": "Transferred the ownership",
  "member.role_updated": "Changed role of %",
  "member.removed": "Removed %",
  "member.left": "% left the organization",
  "invitation.created": "Invited %",
  "invitation.cancelled": "Cancelled the invitation of %",
  "invitation.accepted": "% accepted an invitation",
};

/** The name of what changed: its label at the time, else its id. */
function targetName(event: AuditEvent): string {
  return event.targetLabel ?? event.targetId;
}

/** One sentence that says what was done. */
export function sentenceOf(event: AuditEvent): string {
  const fixed = SENTENCES[event.action];
  if (fixed !== undefined) return fixed.replace("%", () => targetName(event));
  const verb = VERBS[event.action.slice(event.action.indexOf(".") + 1)];
  const noun = NOUNS[event.targetType];
  if (verb === undefined || noun === undefined) return event.action;
  return event.targetLabel === null
    ? `${verb} ${noun}`
    : `${verb} ${noun} ${event.targetLabel}`;
}

/** What changed, as the detail names it: `API key ingest-prod`. */
export function itemOf(event: AuditEvent): string {
  const noun = NOUNS[event.targetType] ?? event.targetType;
  return `${noun.charAt(0).toUpperCase()}${noun.slice(1)} ${targetName(event)}`;
}

/** `ledgerRetentionDays` -> `ledger retention days`; `url` and `usd` stay in capitals. */
export function fieldLabel(field: string): string {
  return camelToWords(field)
    .replace(/\b(url|usd|id)\b/g, (word) => word.toUpperCase())
    .replace(/\b(ids)\b/g, "IDs");
}

/** A stored value as text; an absent side is a dash. */
export function valueText(value: unknown): string {
  if (value === undefined) return "—";
  if (value === null) return "none";
  if (typeof value === "string") return value === "" ? "empty" : value;
  return JSON.stringify(value);
}

/** The secret fields of each target type: the server never stores their values. */
const SECRET_FIELDS: Readonly<Record<string, readonly string[]>> = {
  organization: ["logo"],
  api_key: ["secret"],
  service_key: ["secret"],
  personal_token: ["secret"],
  alert_channel: ["url", "signingSecret"],
  llm_connection: ["apiKey"],
};

/** The server stores `changed` for a secret, on each side it had a value: never the value itself. */
function isSecret(
  targetType: string,
  field: string,
  change: AuditChange,
): boolean {
  if (SECRET_FIELDS[targetType]?.includes(field) !== true) return false;
  const hidden = (v: unknown) => v === undefined || v === "changed";
  return hidden(change.from) && hidden(change.to);
}

function secretText(field: string, change: AuditChange): string {
  const label = field === "secret" ? "secret" : fieldLabel(field);
  if (change.from === undefined) return `${label} set`;
  return `${label} ${change.to === undefined ? "removed" : "changed"}`;
}

/** The short diff of a row: plain text, with the old value apart so it can be struck through. */
export interface Summary {
  label: string;
  from?: string;
  to?: string;
}

/** The short diff of a change; empty when the sentence says it all. */
export function summaryOf(event: AuditEvent): Summary {
  const entries = Object.entries(event.changes);
  if (event.action === "invitation.created") {
    const role = event.changes.role?.to;
    return { label: role === undefined ? "" : `as ${valueText(role)}` };
  }
  const secrets = entries.filter(([field, c]) =>
    isSecret(event.targetType, field, c),
  );
  // A rotation also changes the id and prefix of the key: the secret is what matters.
  const rotated = event.action.endsWith("rotated");
  const differs = entries.filter(
    ([, c]) => c.from !== undefined && c.to !== undefined,
  );
  const [only] = differs;
  if (secrets.length > 0 && (rotated || differs.length <= secrets.length))
    return { label: secrets.map(([f, c]) => secretText(f, c)).join(", ") };
  if (differs.length === 1 && only !== undefined) {
    const [field, change] = only;
    return {
      label: field === "role" ? "" : fieldLabel(field),
      from: valueText(change.from),
      to: valueText(change.to),
    };
  }
  return { label: differs.map(([f]) => fieldLabel(f)).join(", ") };
}

/** Where a change happened: the organization, a project, or a project and environment. */
export function placeOf(event: AuditEvent): string {
  if (event.projectId === null) return "Organization";
  const project = event.projectName ?? "deleted project";
  if (event.environmentId === null) return project;
  return `${project} / ${event.environmentName ?? "deleted environment"}`;
}
