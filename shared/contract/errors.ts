/**
 * The catalogue of every error the API declares. A procedure lists the ones it can raise with
 * `.errors()` and its handler throws only those, through the typed `errors.CODE(...)`. On the wire
 * every error of `/api/v1` has one shape: `{ defined, code, status, message, data? }`.
 * Anything not in here (an unexpected failure, a route that does not exist) is `defined: false`.
 */
import { z } from "zod";
import { licenseReasonSchema } from "../license";
import { degradedSchema, ingestHealthSchema } from "../instance-health";

/** One issue of a request that failed validation, in the form the client shows next to a field. */
const validationIssueSchema = z.object({
  /** Where in the request: field names and array positions, outermost first. */
  path: z.array(z.union([z.string(), z.number()])),
  message: z.string(),
});

/** Every error code of the API: HTTP status, default message and the typed `data` it carries, if any. */
export const errors = {
  /** No valid session. */
  UNAUTHORIZED: { status: 401, message: "Unauthorized" },
  /** A session that may not do this: the role lacks the permission, or the user left the organization. */
  FORBIDDEN: { status: 403, message: "Forbidden" },
  /** The session has no active organization yet: the client sends the user to onboarding. */
  NO_ACTIVE_ORGANIZATION: { status: 409, message: "No active organization" },
  /** The thing does not exist, or exists in another tenant (never tell the two apart). */
  NOT_FOUND: { status: 404, message: "Not found" },
  /** The request is well formed but clashes with the current state (a name in use, a stale version). */
  CONFLICT: { status: 409, message: "Conflict" },
  /** The request does not match the schema of the procedure. */
  VALIDATION: {
    status: 400,
    message: "Input validation failed",
    data: z.object({ issues: z.array(validationIssueSchema) }),
  },
  /** A trace or span sort that no index serves was asked over a window longer than one day. */
  SORT_WINDOW_TOO_LONG: {
    status: 400,
    message: "This sort needs a window of at most 1 day",
    data: z.object({ code: z.literal("sort_window_too_long") }),
  },
  /** A count limit of the plan is reached. `limit` is its name in `shared/limits.ts`. */
  LIMIT_EXCEEDED: {
    status: 409,
    message: "Limit reached",
    data: z.object({
      code: z.literal("limit_reached"),
      limit: z.string(),
      max: z.number(),
    }),
  },
  /** A paid feature that the license does not include. */
  LICENSE_REQUIRED: {
    status: 403,
    message: "Feature not licensed",
    data: z.object({
      code: z.literal("feature_not_licensed"),
      feature: z.string(),
    }),
  },
  /** The license server or a cert refused the request (a bad credential, a cert that does not verify); `data.reason` is a stable code. */
  LICENSE_REJECTED: {
    status: 400,
    message: "License request failed",
    data: z.object({ reason: licenseReasonSchema }),
  },
  /** The request clashes with the license state (instances taken, a cert older than the stored one, no renewal token, another node holds the lease). */
  LICENSE_CONFLICT: {
    status: 409,
    message: "License request failed",
    data: z.object({ reason: licenseReasonSchema }),
  },
  /** The license was cancelled at the license server. */
  LICENSE_CANCELLED: {
    status: 410,
    message: "License request failed",
    data: z.object({ reason: licenseReasonSchema }),
  },
  /** The license server did not answer, or its answer was not usable. */
  LICENSE_SERVER_UNREACHABLE: {
    status: 502,
    message: "License request failed",
    data: z.object({ reason: licenseReasonSchema }),
  },
  /** The license server has no license for the organization (`data.reason` is `not_found`); the 404 of an instance without a license source is the plain `NOT_FOUND`. */
  LICENSE_NOT_FOUND: {
    status: 404,
    message: "License request failed",
    data: z.object({ reason: licenseReasonSchema }),
  },
  /** A password sign-up that the instance does not allow (it is the same answer whether or not the email has an account). */
  SIGNUP_CLOSED: {
    status: 403,
    message: "Sign-up is closed on this instance.",
    data: z.object({ code: z.literal("signup_closed") }),
  },
  /** The first-admin setup was asked for an email that `CTXFLOW_INSTANCE_ADMINS` does not list. Only `setup` raises it: it is reachable while the instance has no user, so it reveals no account. */
  NOT_INSTANCE_ADMIN: {
    status: 403,
    message: "This email is not listed as an instance administrator.",
    data: z.object({ code: z.literal("not_instance_admin") }),
  },
  /** The first-admin setup was asked when a user already exists. Only `setup` raises it: whether the instance is set up is public (`setupOpen`). */
  ALREADY_SET_UP: {
    status: 409,
    message: "This instance is already set up.",
    data: z.object({ code: z.literal("already_set_up") }),
  },
  /** The caller asked for more than its rate allows. */
  RATE_LIMITED: { status: 429, message: "Too many requests" },
  /** The body is bigger than the endpoint accepts. */
  PAYLOAD_TOO_LARGE: { status: 413, message: "Payload too large" },
  /** The thing existed and was retired for good. */
  GONE: { status: 410, message: "Gone" },
  /** The service answers but a dependency does not (`GET /api/v1/health`): the body is the health report. */
  DEGRADED: {
    status: 503,
    message: "Database unreachable",
    data: degradedSchema,
  },
  /** The newest ingested event is older than `CTXFLOW_INGEST_STALE_HOURS`. */
  INGEST_STALE: {
    status: 503,
    message: "Ingestion is stale",
    data: ingestHealthSchema,
  },
  /** A dependency cannot be read, so the answer is unknown. */
  UNAVAILABLE: { status: 503, message: "Service unavailable" },
} as const;

/** The error of a request that needs a session and nothing else (`requireSession`: it only ever raises 401). */
export const sessionErrors = {
  UNAUTHORIZED: errors.UNAUTHORIZED,
} as const;

/** The errors of a request that needs an instance admin: the session's and the 403 for anyone else. */
export const instanceAdminErrors = {
  ...sessionErrors,
  FORBIDDEN: errors.FORBIDDEN,
} as const;

/** The three errors of a request that needs a session and an active organization (`requirePermission`). */
export const tenantErrors = {
  UNAUTHORIZED: errors.UNAUTHORIZED,
  NO_ACTIVE_ORGANIZATION: errors.NO_ACTIVE_ORGANIZATION,
  FORBIDDEN: errors.FORBIDDEN,
} as const;

/**
 * `tenantErrors` plus the 429 of the per-key rate limit: the base of every public procedure, which
 * a service key, personal token or OAuth token may call (`requireCredential`), and the 503 of an OAuth key set that cannot be read. A cookie never gets them.
 */
export const keyErrors = {
  ...tenantErrors,
  RATE_LIMITED: errors.RATE_LIMITED,
  UNAVAILABLE: errors.UNAVAILABLE,
} as const;
