// Generated from the Go core by `make shared-gen` (go/tools/sharedgen): do not edit.

/**
 * Every error code of the API with its HTTP status and default message. `declarable` codes may be
 * declared by an operation; the others are the transport's own answers and always have `defined: false`.
 */
export const ERROR_CODES = {
  ALREADY_SET_UP: {
    status: 409,
    message: "This instance is already set up.",
    declarable: true,
  },
  BAD_REQUEST: {
    status: 400,
    message: "Bad request",
    declarable: false,
  },
  CONFLICT: {
    status: 409,
    message: "Conflict",
    declarable: true,
  },
  DEGRADED: {
    status: 503,
    message: "Database unreachable",
    declarable: true,
  },
  FORBIDDEN: {
    status: 403,
    message: "Forbidden",
    declarable: true,
  },
  GONE: {
    status: 410,
    message: "Gone",
    declarable: true,
  },
  INGEST_STALE: {
    status: 503,
    message: "Ingestion is stale",
    declarable: true,
  },
  INTERNAL_SERVER_ERROR: {
    status: 500,
    message: "Internal server error",
    declarable: false,
  },
  LICENSE_CANCELLED: {
    status: 410,
    message: "License request failed",
    declarable: true,
  },
  LICENSE_CONFLICT: {
    status: 409,
    message: "License request failed",
    declarable: true,
  },
  LICENSE_NOT_FOUND: {
    status: 404,
    message: "License request failed",
    declarable: true,
  },
  LICENSE_REJECTED: {
    status: 400,
    message: "License request failed",
    declarable: true,
  },
  LICENSE_REQUIRED: {
    status: 403,
    message: "Feature not licensed",
    declarable: true,
  },
  LICENSE_SERVER_UNREACHABLE: {
    status: 502,
    message: "License request failed",
    declarable: true,
  },
  LIMIT_EXCEEDED: {
    status: 409,
    message: "Limit reached",
    declarable: true,
  },
  METHOD_NOT_ALLOWED: {
    status: 405,
    message: "Method not allowed",
    declarable: false,
  },
  NOT_FOUND: {
    status: 404,
    message: "Not found",
    declarable: true,
  },
  NOT_INSTANCE_ADMIN: {
    status: 403,
    message: "This email is not listed as an instance administrator.",
    declarable: true,
  },
  NO_ACTIVE_ORGANIZATION: {
    status: 409,
    message: "No active organization",
    declarable: true,
  },
  PAYLOAD_TOO_LARGE: {
    status: 413,
    message: "Payload too large",
    declarable: true,
  },
  RATE_LIMITED: {
    status: 429,
    message: "Too many requests",
    declarable: true,
  },
  REQUEST_TIMEOUT: {
    status: 408,
    message: "Request timeout",
    declarable: false,
  },
  SIGNUP_CLOSED: {
    status: 403,
    message: "Sign-up is closed on this instance.",
    declarable: true,
  },
  SORT_WINDOW_TOO_LONG: {
    status: 400,
    message: "This sort needs a window of at most 1 day",
    declarable: true,
  },
  UNAUTHORIZED: {
    status: 401,
    message: "Unauthorized",
    declarable: true,
  },
  UNAVAILABLE: {
    status: 503,
    message: "Service unavailable",
    declarable: true,
  },
  UNSUPPORTED_MEDIA_TYPE: {
    status: 415,
    message: "Unsupported media type",
    declarable: false,
  },
  VALIDATION: {
    status: 400,
    message: "Input validation failed",
    declarable: true,
  },
} as const;

export type ErrorCode = keyof typeof ERROR_CODES;
