/**
 * The catalogue of every error the API declares. A procedure lists the ones it can raise with
 * `.errors()` and its handler throws only those, through the typed `errors.CODE(...)`. On the wire
 * every error of `/api` has one shape: `{ defined, code, status, message, data? }`.
 * Anything not in here (an unexpected failure, a route that does not exist) is `defined: false`.
 */
import { z } from "zod";

/** One issue of a request that failed validation, in the form the client shows next to a field. */
export const validationIssueSchema = z.object({
  /** Where in the request: field names and array positions, outermost first. */
  path: z.array(z.union([z.string(), z.number()])),
  message: z.string(),
});

export type ValidationIssue = z.infer<typeof validationIssueSchema>;

/** The state of the database check of `GET /api/health`. */
export const degradedSchema = z.object({
  status: z.literal("degraded"),
  db: z.literal("unreachable"),
  semconv: z.string(),
});

/** Result of the ingest check: ages and booleans only, never tenant data (`checkIngest`). */
export const ingestHealthSchema = z.object({
  /** `off`: check disabled; `empty`: nothing ingested yet; `fresh`; `stale`. */
  status: z.enum(["off", "empty", "fresh", "stale"]),
  stale: z.boolean(),
  /** Seconds since the newest ingested event of the deployment, null when there is none. */
  ageSeconds: z.number().int().nonnegative().nullable(),
  /** The configured threshold in hours, null when the check is off. */
  staleAfterHours: z.number().positive().nullable(),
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
  /** A count limit of the plan is reached. `limit` is its name in `shared/limits.ts`. */
  LIMIT_EXCEEDED: {
    status: 409,
    message: "Limit reached",
    data: z.object({ limit: z.string(), max: z.number() }),
  },
  /** A paid feature that the license does not include. */
  LICENSE_REQUIRED: {
    status: 403,
    message: "Feature not licensed",
    data: z.object({ feature: z.string() }),
  },
  /** The caller asked for more than its rate allows. */
  RATE_LIMITED: { status: 429, message: "Too many requests" },
  /** The body is bigger than the endpoint accepts. */
  PAYLOAD_TOO_LARGE: { status: 413, message: "Payload too large" },
  /** The thing existed and was retired for good. */
  GONE: { status: 410, message: "Gone" },
  /** The service answers but a dependency does not (`GET /api/health`): the body is the health report. */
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

/** The three errors of a request that needs a session and an active organization (`requirePermission`). */
export const tenantErrors = {
  UNAUTHORIZED: errors.UNAUTHORIZED,
  NO_ACTIVE_ORGANIZATION: errors.NO_ACTIVE_ORGANIZATION,
  FORBIDDEN: errors.FORBIDDEN,
} as const;
