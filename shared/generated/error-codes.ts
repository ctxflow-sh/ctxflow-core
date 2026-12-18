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

interface AlreadySetUpData {
  code: "already_set_up";
}

interface DegradedData {
  status: "degraded";
  db: "unreachable";
  semconv: string;
}

interface IngestHealthData {
  status: "off" | "empty" | "fresh" | "stale";
  stale: boolean;
  ageSeconds: number | null;
  staleAfterHours: number | null;
}

interface LicenseReasonData {
  reason:
    | "invalid_credential"
    | "max_instances"
    | "license_cancelled"
    | "unreachable"
    | "bad_grant"
    | "older_cert"
    | "busy"
    | "lease_lost"
    | "not_activated"
    | "not_found"
    | "replace_required"
    | "malformed"
    | "too_many_signatures"
    | "duplicate_signature"
    | "payload_values"
    | "bad_signature"
    | "missing_signature"
    | "unknown_version"
    | "invalid_payload"
    | "iat_after_exp"
    | "wrong_instance"
    | "wrong_scope"
    | "wrong_org"
    | "unknown_org"
    | "not_initialized";
}

interface FeatureData {
  code: "feature_not_licensed";
  feature: string;
}

interface LimitData {
  code: "limit_reached";
  limit: string;
  max: number;
}

interface NotInstanceAdminData {
  code: "not_instance_admin";
}

interface SignupClosedData {
  code: "signup_closed";
}

interface SortWindowData {
  code: "sort_window_too_long";
}

interface ValidationData {
  issues: Array<{
    path: Array<string | number>;
    message: string;
  }>;
}

/** The `data` of each error code that carries one. */
export interface ErrorData {
  ALREADY_SET_UP: AlreadySetUpData;
  DEGRADED: DegradedData;
  INGEST_STALE: IngestHealthData;
  LICENSE_CANCELLED: LicenseReasonData;
  LICENSE_CONFLICT: LicenseReasonData;
  LICENSE_NOT_FOUND: LicenseReasonData;
  LICENSE_REJECTED: LicenseReasonData;
  LICENSE_REQUIRED: FeatureData;
  LICENSE_SERVER_UNREACHABLE: LicenseReasonData;
  LIMIT_EXCEEDED: LimitData;
  NOT_INSTANCE_ADMIN: NotInstanceAdminData;
  SIGNUP_CLOSED: SignupClosedData;
  SORT_WINDOW_TOO_LONG: SortWindowData;
  VALIDATION: ValidationData;
}
