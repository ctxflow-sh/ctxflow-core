// Generated from the Go core by `make shared-gen` (go/tools/sharedgen): do not edit.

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
