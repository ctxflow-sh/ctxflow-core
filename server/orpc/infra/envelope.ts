import { errors as catalogue } from "#shared/contract/errors";
import { DomainError } from "../../errors";
import { isIssueList, toPublicIssues } from "./issues";

/** The error body of every `/api` route outside `/api/auth`: the JSON of an oRPC error. */
export interface ErrorEnvelope {
  defined: false;
  code: string;
  status: number;
  message: string;
  data?: unknown;
}

/** What the envelope needs of an error that did not come from oRPC (an h3 `createError`, or any `Error`). */
export interface HttpErrorLike {
  statusCode?: number;
  statusMessage?: string;
  message?: string;
  data?: unknown;
  /** Set by h3 on an error that was not created on purpose (a bug, a failed query). */
  unhandled?: boolean;
  fatal?: boolean;
  /** h3 wraps an error thrown by a handler (a `DomainError`, a bug) as the `cause` of its own. */
  cause?: unknown;
}

/** Codes of the statuses that old h3 handlers and the CSRF guard use, named as the catalogue (`shared/contract/errors.ts`) names them. */
const CODE_BY_STATUS: Readonly<Record<number, string>> = {
  400: "BAD_REQUEST",
  401: "UNAUTHORIZED",
  403: "FORBIDDEN",
  404: "NOT_FOUND",
  405: "METHOD_NOT_ALLOWED",
  409: "CONFLICT",
  410: "GONE",
  413: "PAYLOAD_TOO_LARGE",
  415: "UNSUPPORTED_MEDIA_TYPE",
  429: "RATE_LIMITED",
  503: "UNAVAILABLE",
};

const INTERNAL = "INTERNAL_SERVER_ERROR";

/**
 * The `data.code` that old h3 handlers and helpers set for a refusal, as the catalogue code it
 * will have once its domain moved. The `data` itself is left as it is until then.
 */
const CODE_BY_DATA_CODE: Readonly<Record<string, string>> = {
  feature_not_licensed: "LICENSE_REQUIRED",
  limit_reached: "LIMIT_EXCEEDED",
  no_active_organization: "NO_ACTIVE_ORGANIZATION",
};

function plainObject(value: unknown): Record<string, unknown> | undefined {
  return typeof value === "object" &&
    value !== null &&
    !Array.isArray(value) &&
    !(value instanceof Error)
    ? Object.fromEntries(Object.entries(value))
    : undefined;
}

/** The `DomainError` that an error is, or that h3 wrapped (as its `cause`) when a handler threw it. */
export function domainErrorOf(error: HttpErrorLike): DomainError | undefined {
  const domain = error instanceof DomainError ? error : error.cause;
  return domain instanceof DomainError ? domain : undefined;
}

/** The HTTP status of a `DomainError`, from the catalogue. */
export function domainStatus(error: DomainError): number {
  return catalogue[error.code].status;
}

/** The envelope of a `DomainError`: the status and default message come from the catalogue. */
function domainEnvelope(error: DomainError): ErrorEnvelope {
  const envelope: ErrorEnvelope = {
    defined: false,
    code: error.code,
    status: domainStatus(error),
    message: error.message || catalogue[error.code].message,
  };
  if (error.data !== undefined) {
    envelope.data = error.data;
  } else {
    // h3 wire compatibility: a code with no data schema that the h3 routes always answered with a
    // `data.code` marker keeps it here (the oRPC wire of the same code has no data).
    const marker = Object.keys(CODE_BY_DATA_CODE).find(
      (key) => CODE_BY_DATA_CODE[key] === error.code,
    );
    if (marker !== undefined) envelope.data = { code: marker };
  }
  return envelope;
}

/**
 * The error envelope of an error that did not come from an oRPC procedure: the CSRF guard, a route
 * that does not exist, an h3 handler that has not moved to the contract yet, or a bug. Nothing
 * internal leaves (the `data` of an intentional error passes as it is): an error that was not created on purpose is a bare 500, never its message or stack.
 */
export function toEnvelope(error: HttpErrorLike): ErrorEnvelope {
  const domain = domainErrorOf(error);
  if (domain) return domainEnvelope(domain);
  const status = error.statusCode ?? 500;
  if (error.unhandled === true || error.fatal === true || status < 400) {
    return {
      defined: false,
      code: INTERNAL,
      status: 500,
      message: "Internal server error",
    };
  }
  const message =
    error.statusMessage ||
    error.message ||
    (CODE_BY_STATUS[status] ?? INTERNAL);
  const data = plainObject(error.data);
  const issues = data?.issues;
  if (status === 400 && isIssueList(issues)) {
    return {
      defined: false,
      code: "VALIDATION",
      status,
      message: "Input validation failed",
      data: { issues: toPublicIssues(issues) },
    };
  }
  const dataCode = data?.code;
  const envelope: ErrorEnvelope = {
    defined: false,
    code:
      (typeof dataCode === "string"
        ? CODE_BY_DATA_CODE[dataCode]
        : undefined) ??
      CODE_BY_STATUS[status] ??
      (status >= 500 ? INTERNAL : "BAD_REQUEST"),
    status,
    message,
  };
  if (data !== undefined) envelope.data = data;
  return envelope;
}
