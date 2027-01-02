/** A failed API call: the error envelope the server answers with (`{ defined, code, status, message, data? }`). */
export class ApiError extends Error {
  readonly code: string;
  readonly status: number;
  readonly data: unknown;

  constructor(
    code: string,
    init: {
      status: number;
      message?: string;
      data?: unknown;
    },
  ) {
    super(init.message ?? code);
    this.name = "ApiError";
    this.code = code;
    this.status = init.status;
    this.data = init.data;
  }
}

/**
 * The `ApiError` of a response that is not 2xx: `body` is what the client parsed from it. Only the
 * envelope (or a `{ message }` body of the account routes) is trusted; any other body (a proxy page, upstream text)
 * is dropped and the HTTP status text is the message.
 */
export function apiErrorOf(
  body: unknown,
  status: number,
  statusText = "",
): ApiError {
  const { code, message, data } = asRecord(body);
  const isEnvelope = typeof code === "string";
  // The account routes answer `{ code?, message }`: a rule of the server has a message and no code.
  return new ApiError(isEnvelope ? code : "UNKNOWN", {
    status,
    message:
      typeof message === "string" && (isEnvelope || message !== "")
        ? message
        : statusText,
    data: isEnvelope ? data : undefined,
  });
}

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

/** Lowercase words of a text, split on camelCase, `_`, `-`, spaces and any other separator. */
function splitWords(text: string): string[] {
  return text
    .replace(/([a-z0-9])([A-Z])/g, "$1 $2")
    .toLowerCase()
    .split(/[^a-z0-9]+/)
    .filter((word) => word !== "");
}

/** True when the text of an issue already names its field (`invalid name` for `name`, not `username`): a prefix would repeat it. */
function namesItsField(issue: Issue): boolean {
  const last = issue.path.at(-1);
  if (typeof last !== "string") return false;
  const words = splitWords(last);
  if (words.length === 0) return false;
  const text = splitWords(issue.message);
  // Whole words in sequence: `name` is not in `username`.
  return text.some((_, i) => words.every((word, j) => text[i + j] === word));
}

/** The issues of a VALIDATION error, each with the path of its field; none for any other failure. */
export function validationIssues(error: unknown): Issue[] {
  if (!(error instanceof ApiError)) return [];
  const { issues } = asRecord(error.data);
  return Array.isArray(issues) ? issues.filter(isIssue) : [];
}

/**
 * `<field>: <rule>` for each issue of a VALIDATION error (up to 3), or null when it carries none.
 * A single issue whose text already names its field is shown as it is (`Invalid name`).
 */
function validationMessage(error: ApiError): string | null {
  const valid = validationIssues(error);
  const [only] = valid;
  if (valid.length === 1 && only !== undefined && namesItsField(only)) {
    return capitalize(only.message);
  }
  return valid.length > 0 ? valid.slice(0, 3).map(issueText).join("; ") : null;
}

/** True for a 403 whose text is the bare default ("Forbidden") or empty: no reason worth showing. */
function isBareForbidden(error: ApiError): boolean {
  const text = error.message.trim();
  return (
    error.status === 403 && (text === "" || /(^|\s)forbidden$/i.test(text))
  );
}

/**
 * Human-readable message of a failed call. For `/api` it reads the error envelope
 * (`{ defined, code, status, message, data? }`, as an `ApiError`): the issues of a VALIDATION
 * error, a text for a bare 403, else the server's message. An object with a `message` (a plain
 * `{ status, message }`) gives its message. Anything else (a network failure, a bug in the
 * page) gets `fallback`.
 */
export function errorMessage(error: unknown, fallback: string): string {
  if (error instanceof ApiError) {
    const validation = validationMessage(error);
    if (validation !== null) return validation;
    if (isBareForbidden(error)) return FORBIDDEN_MESSAGE;
    return error.message !== "" ? error.message : fallback;
  }
  if (error instanceof Error) return fallback;
  const { message } = asRecord(error);
  return typeof message === "string" && message !== "" ? message : fallback;
}

/** HTTP status of a failed call (the envelope's `status`, or the `status` of a plain error object), when it has one. */
export function errorStatus(error: unknown): number | null {
  if (error instanceof ApiError) return error.status;
  const { status } = asRecord(error);
  return typeof status === "number" ? status : null;
}

/** The `code` of the error envelope of a failed call (`INVALID_TOKEN`, `VALIDATION_ERROR`, ...), when it has one. */
export function errorEnvelopeCode(error: unknown): string | null {
  if (error instanceof ApiError) return error.code;
  const { code } = asRecord(error);
  return typeof code === "string" ? code : null;
}

/** A string field of the `data` of an API error envelope (`code`, `reason`, ...), or null. */
function errorData(error: unknown, key: string): string | null {
  if (!(error instanceof ApiError)) return null;
  const value = asRecord(error.data)[key];
  return typeof value === "string" ? value : null;
}

/** The stable `data.reason` of a failed license call (`invalid_credential`, `max_instances`, ...), when it has one. */
export function errorReason(error: unknown): string | null {
  return errorData(error, "reason");
}

/** The `data.code` a declared error carries (`limit_reached`, `feature_not_licensed`, ...), when it has one. */
export function errorCode(error: unknown): string | null {
  return errorData(error, "code");
}

/** The `data.max` of a `limit_reached` error: how many there can be; null for any other failure. */
export function limitMax(error: unknown): number | null {
  if (errorCode(error) !== "limit_reached" || !(error instanceof ApiError))
    return null;
  const { max } = asRecord(error.data);
  return typeof max === "number" ? max : null;
}

/** True for a call that does not exist or is malformed (404, 400): a page of it is "not found", not a retry. */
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
