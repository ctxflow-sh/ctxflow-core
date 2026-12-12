import { z } from "zod";

/** One zod issue as it travels in a 400 response (h3 `Validation Error`), only the parts that are read. */
const issueSchema = z.object({
  code: z.string(),
  path: z.array(z.union([z.string(), z.number()])),
  message: z.string(),
  origin: z.string().optional(),
  minimum: z.union([z.number(), z.string()]).optional(),
  maximum: z.union([z.number(), z.string()]).optional(),
});
type Issue = z.infer<typeof issueSchema>;
const issuesSchema = z.array(issueSchema);

/** The issues of a validation error: a JSON string (h3 sends `ZodError.message`) or an array. */
function parseIssues(value: unknown): Issue[] {
  let raw = value;
  if (typeof raw === "string") {
    try {
      raw = JSON.parse(raw);
    } catch {
      return [];
    }
  }
  const parsed = issuesSchema.safeParse(raw);
  return parsed.success ? parsed.data : [];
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

/** `3 characters`, `1 item`: the unit of a size bound, empty for a number. */
function sizeUnit(issue: Issue, n: number | string): string {
  const plural = Number(n) === 1 ? "" : "s";
  if (issue.origin === "string") return ` character${plural}`;
  if (issue.origin === "array") return ` item${plural}`;
  return "";
}

/** Plain-English rule of an issue (`must be at most 3650`); zod's own message when the code is not mapped. */
function issueRule(issue: Issue): string {
  if (issue.code === "too_big" && issue.maximum !== undefined) {
    return `must be at most ${issue.maximum}${sizeUnit(issue, issue.maximum)}`;
  }
  if (issue.code === "too_small" && issue.minimum !== undefined) {
    return `must be at least ${issue.minimum}${sizeUnit(issue, issue.minimum)}`;
  }
  if (issue.code === "invalid_type") {
    return /received undefined/.test(issue.message)
      ? "is required"
      : "has the wrong type";
  }
  return issue.message.charAt(0).toLowerCase() + issue.message.slice(1);
}

/** Narrows `value` to an object, so a key can be read from it. */
function asRecord(value: unknown): Record<string, unknown> {
  return typeof value === "object" && value !== null
    ? Object.fromEntries(Object.entries(value))
    : {};
}

/** `<field>: <rule>` of one issue. */
function issueText(issue: Issue): string {
  const field = fieldLabel(issue.path);
  return field === ""
    ? capitalize(issueRule(issue))
    : `${field}: ${issueRule(issue)}`;
}

/** `<field>: <rule>` for each zod issue found in a failed request (up to 3), or null when it carries none. */
function validationMessage(error: unknown): string | null {
  const body = asRecord(asRecord(error).data);
  const inner = asRecord(body.data);
  const sources = [inner.issues, inner.message, body.message];
  for (const source of sources) {
    const issues = parseIssues(source);
    if (issues.length > 0) return issues.slice(0, 3).map(issueText).join("; ");
  }
  return null;
}

/** Shown for any 403: the server's own text is a bare "Forbidden". A role change while the page was open is the usual cause. */
const FORBIDDEN_MESSAGE =
  "You don't have permission to do this. Your role may have changed: reload the page to see what you can do.";

/** True for a 403 whose text is the bare default ("Forbidden") or empty: no reason worth showing. */
function isBareForbidden(error: object): boolean {
  if (errorStatus(error) !== 403) return false;
  const { statusMessage, message } = asRecord(error);
  const text = statusMessage || message;
  return (
    typeof text !== "string" ||
    text.trim() === "" ||
    /(^|\s)forbidden$/i.test(text.trim())
  );
}

/** Human-readable message of a failed request (zod validation issues, Nitro `statusMessage`, Better Auth `message`). */
export function errorMessage(error: unknown, fallback: string): string {
  if (typeof error === "object" && error !== null) {
    const validation = validationMessage(error);
    if (validation !== null) return validation;
    if (isBareForbidden(error)) return FORBIDDEN_MESSAGE;
    if (
      "statusMessage" in error &&
      typeof error.statusMessage === "string" &&
      error.statusMessage !== ""
    ) {
      return error.statusMessage;
    }
    if (
      "message" in error &&
      typeof error.message === "string" &&
      error.message !== ""
    ) {
      return error.message;
    }
  }
  return fallback;
}

/** HTTP status of a failed request, when it has one. */
export function errorStatus(error: unknown): number | null {
  if (typeof error === "object" && error !== null) {
    if ("statusCode" in error && typeof error.statusCode === "number") {
      return error.statusCode;
    }
    if ("status" in error && typeof error.status === "number") {
      return error.status;
    }
  }
  return null;
}

/** The `data.code` a server error carries (`createError({ data: { code } })`), when it has one. */
export function errorCode(error: unknown): string | null {
  if (typeof error !== "object" || error === null || !("data" in error)) {
    return null;
  }
  const body = error.data;
  if (typeof body !== "object" || body === null) return null;
  // ofetch nests the server body one level: `{ data: { code } }`.
  const inner =
    "data" in body && typeof body.data === "object" ? body.data : body;
  return typeof inner === "object" &&
    inner !== null &&
    "code" in inner &&
    typeof inner.code === "string"
    ? inner.code
    : null;
}

/** True for a request that does not exist or is malformed (404, 400): a page of it is "not found", not a retry. */
export function isNotFound(error: unknown): boolean {
  const status = errorStatus(error);
  return status === 404 || status === 400;
}

/** True for a request cancelled by the browser (navigation away): not a failure to show. */
export function isAbort(error: unknown): boolean {
  if (!(error instanceof Error)) return false;
  return (
    error.name === "AbortError" ||
    (error.cause instanceof Error && error.cause.name === "AbortError")
  );
}
