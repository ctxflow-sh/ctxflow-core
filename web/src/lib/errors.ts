import { ORPCError } from "@orpc/client";

/** Shown for a bare 403: the server's own text says only "Forbidden". A role change while the page was open is the usual cause. */
const FORBIDDEN_MESSAGE =
  "You don't have permission to do this. Your role may have changed: reload the page to see what you can do.";

/** One issue of a VALIDATION error, as the server sends it (`data.issues`). */
interface Issue {
  path: (string | number)[];
  message: string;
}

/** Narrows a value to an object so a key can be read from it. */
function asRecord(value: unknown): Record<string, unknown> {
  return typeof value === "object" && value !== null
    ? Object.fromEntries(Object.entries(value))
    : {};
}

function isIssue(value: unknown): value is Issue {
  const issue = asRecord(value);
  return Array.isArray(issue.path) && typeof issue.message === "string";
}

/** Capitalizes the first letter. */
function capitalize(text: string): string {
  return text.charAt(0).toUpperCase() + text.slice(1);
}

/** `ledgerRetentionDays` -> `Ledger retention days`; `["tags", 0, "k"]` -> `Tags item 1 k`. */
function fieldLabel(path: Issue["path"]): string {
  const words = path.map((segment) =>
    typeof segment === "number"
      ? `item ${segment + 1}`
      : segment.replace(/([a-z0-9])([A-Z])/g, "$1 $2").toLowerCase(),
  );
  return capitalize(words.join(" "));
}

/** `<field>: <rule>` of one issue. */
function issueText(issue: Issue): string {
  const field = fieldLabel(issue.path);
  const rule = issue.message.charAt(0).toLowerCase() + issue.message.slice(1);
  return field === "" ? capitalize(rule) : `${field}: ${rule}`;
}

/** `<field>: <rule>` for each issue of a VALIDATION error (up to 3), or null when it carries none. */
function validationMessage(error: ORPCError<string, unknown>): string | null {
  const issues = asRecord(error.data).issues;
  if (!Array.isArray(issues)) return null;
  const valid = issues.filter(isIssue);
  return valid.length > 0 ? valid.slice(0, 3).map(issueText).join("; ") : null;
}

/** True for a 403 whose text is the bare default ("Forbidden") or empty: no reason worth showing. */
function isBareForbidden(error: ORPCError<string, unknown>): boolean {
  const text = error.message.trim();
  return (
    error.status === 403 && (text === "" || /(^|\s)forbidden$/i.test(text))
  );
}

/**
 * Human-readable message of a failed API call. It reads the error envelope of `/api` only
 * (`{ defined, code, status, message, data? }`, as an `ORPCError`): the issues of a VALIDATION
 * error, a text for a bare 403, else the server's message. Anything else (a network failure, a
 * bug in the page) gets `fallback`.
 */
export function errorMessage(error: unknown, fallback: string): string {
  if (!(error instanceof ORPCError)) return fallback;
  const validation = validationMessage(error);
  if (validation !== null) return validation;
  if (isBareForbidden(error)) return FORBIDDEN_MESSAGE;
  return error.message !== "" ? error.message : fallback;
}
