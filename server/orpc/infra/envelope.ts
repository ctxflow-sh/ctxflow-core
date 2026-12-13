import { gateErrorSchema } from "#shared/entitlements";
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
  statusCode?: number | undefined;
  statusMessage?: string | undefined;
  message?: string | undefined;
  data?: unknown;
  /** Set by h3 on an error that was not created on purpose (a bug, a failed query). */
  unhandled?: boolean | undefined;
  fatal?: boolean | undefined;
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

function plainObject(value: unknown): Record<string, unknown> | undefined {
  return typeof value === "object" &&
    value !== null &&
    !Array.isArray(value) &&
    !(value instanceof Error)
    ? Object.fromEntries(Object.entries(value))
    : undefined;
}

/** A failed refusal of the entitlement gates (`feature_not_licensed`, `limit_reached`) as its catalogue error, or undefined. */
function gateEnvelope(
  data: unknown,
  status: number,
  message: string,
): ErrorEnvelope | undefined {
  const gate = gateErrorSchema.safeParse(data);
  if (!gate.success) return undefined;
  if (gate.data.code === "feature_not_licensed") {
    return {
      defined: false,
      code: "LICENSE_REQUIRED",
      status,
      message,
      data: { feature: gate.data.feature },
    };
  }
  return {
    defined: false,
    code: "LIMIT_EXCEEDED",
    status,
    message,
    data: { limit: gate.data.limit, max: gate.data.max },
  };
}

/**
 * The error envelope of an error that did not come from an oRPC procedure: the CSRF guard, a route
 * that does not exist, an h3 handler that has not moved to the contract yet, or a bug. Nothing
 * internal leaves: an error that was not created on purpose is a bare 500, never its message or stack.
 */
export function toEnvelope(error: HttpErrorLike): ErrorEnvelope {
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
  const gate = gateEnvelope(data, status, message);
  if (gate !== undefined) return gate;
  const envelope: ErrorEnvelope = {
    defined: false,
    code: CODE_BY_STATUS[status] ?? (status >= 500 ? INTERNAL : "BAD_REQUEST"),
    status,
    message,
  };
  if (data !== undefined) envelope.data = data;
  return envelope;
}
