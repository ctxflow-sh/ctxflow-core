/**
 * TRANSITION BRIDGE. Many helpers that the h3 routes still use (`requirePermission`,
 * `getEntitlements`, `withEnvironment`, ...) fail with h3 `createError`. `viaH3` lets a procedure
 * call one of them and get the error its contract declares, so the helper is not copied. New
 * checks are written as oRPC middleware that throws `errors.X(...)` directly. When the last h3
 * route is gone the helpers throw declared errors themselves and this file is deleted.
 *
 * Mapped by HTTP status (and the `data.code` the helpers set):
 *   400 `sort_window_too_long` SORT_WINDOW_TOO_LONG · 400 VALIDATION (issues of a zod error, else none) · 401 UNAUTHORIZED · 403 FORBIDDEN ·
 *   404 NOT_FOUND · 409 NO_ACTIVE_ORGANIZATION (`no_active_organization`) or CONFLICT ·
 *   410 GONE · 413 PAYLOAD_TOO_LARGE · 429 RATE_LIMITED ·
 *   403 `feature_not_licensed` LICENSE_REQUIRED · 409 `limit_reached` LIMIT_EXCEEDED.
 */
import { isDefinedError } from "@orpc/server";
import { isError } from "h3";
import type { H3Error } from "h3";
import type { z } from "zod";
import { gateErrorSchema } from "#shared/entitlements";
import { isIssueList, toPublicIssues } from "./infra/issues";
import { isStatementTimeout } from "../trace";
import type { PublicIssue } from "./infra/issues";

/** The constructor of a declared error without data (`errors.NOT_FOUND`). */
type Raise = (options?: { message?: string }) => Error;
/** The constructor of a declared error that carries typed data. */
type RaiseWith<D> = (options: { message?: string; data: D }) => Error;

/**
 * The errors an h3 error can become. A procedure passes its own `errors`. oRPC's `errors` has a
 * constructor for every code, declared or not; only a declared one yields a `defined` error, and
 * only those are used (see `declared`).
 */
export interface BridgeErrors {
  UNAUTHORIZED?: Raise;
  FORBIDDEN?: Raise;
  NO_ACTIVE_ORGANIZATION?: Raise;
  NOT_FOUND?: Raise;
  CONFLICT?: Raise;
  GONE?: Raise;
  PAYLOAD_TOO_LARGE?: Raise;
  RATE_LIMITED?: Raise;
  VALIDATION?: RaiseWith<{ issues: PublicIssue[] }>;
  SORT_WINDOW_TOO_LONG?: RaiseWith<{ code: "sort_window_too_long" }>;
  LICENSE_REQUIRED?: RaiseWith<{
    code: "feature_not_licensed";
    feature: string;
  }>;
  LIMIT_EXCEEDED?: RaiseWith<{
    code: "limit_reached";
    limit: string;
    max: number;
  }>;
}

/** What the h3 helpers put in `data.code` of the 409 of a session without an active organization. */
const NO_ACTIVE_ORGANIZATION = "no_active_organization";

function dataCode(data: unknown): unknown {
  return typeof data === "object" && data !== null && "code" in data
    ? data.code
    : undefined;
}

/** The zod issues an h3 validation error carries in `data.issues`, in the public form. */
function issuesOf(data: unknown): PublicIssue[] {
  const issues =
    typeof data === "object" && data !== null && "issues" in data
      ? data.issues
      : undefined;
  return isIssueList(issues) ? toPublicIssues(issues) : [];
}

/** The error if the procedure declared its code (`defined`), else undefined: an undeclared one is not usable. */
function declared(error: Error | undefined): Error | undefined {
  return isDefinedError(error) ? error : undefined;
}

/** The declared error for a refusal of the entitlement gates (`feature_not_licensed`, `limit_reached`). */
function gateError(
  errors: BridgeErrors,
  gate: z.infer<typeof gateErrorSchema>,
  message: string | undefined,
): Error | undefined {
  return gate.code === "feature_not_licensed"
    ? errors.LICENSE_REQUIRED?.({ message, data: gate })
    : errors.LIMIT_EXCEEDED?.({
        message,
        data: gate,
      });
}

/** The error the procedure built for an h3 error (declared or not), by status. */
function errorFor(errors: BridgeErrors, error: H3Error): Error | undefined {
  const message = error.statusMessage || undefined;
  const gate = gateErrorSchema.safeParse(error.data);
  if (gate.success) return gateError(errors, gate.data, message);
  switch (error.statusCode) {
    case 400:
      // The old trace reader's refusal of a slow sort: the client reads `data.code`.
      if (dataCode(error.data) === "sort_window_too_long") {
        return errors.SORT_WINDOW_TOO_LONG?.({
          message,
          data: { code: "sort_window_too_long" },
        });
      }
      return errors.VALIDATION?.({
        message,
        data: { issues: issuesOf(error.data) },
      });
    case 401:
      return errors.UNAUTHORIZED?.({ message });
    case 403:
      return errors.FORBIDDEN?.({ message });
    case 404:
      return errors.NOT_FOUND?.({ message });
    case 409:
      return dataCode(error.data) === NO_ACTIVE_ORGANIZATION
        ? errors.NO_ACTIVE_ORGANIZATION?.({ message })
        : errors.CONFLICT?.({ message });
    case 410:
      return errors.GONE?.({ message });
    case 413:
      return errors.PAYLOAD_TOO_LARGE?.({ message });
    case 429:
      return errors.RATE_LIMITED?.({ message });
    default:
      return undefined;
  }
}

/**
 * Runs a helper that fails with h3 `createError` and throws the matching error the procedure
 * declared. A refusal the procedure did not declare is rethrown as it is: it ends as a logged 500,
 * so a missing `.errors()` entry shows in the first test.
 */
export async function viaH3<T>(
  errors: BridgeErrors,
  run: () => Promise<T>,
): Promise<T> {
  try {
    return await run();
  } catch (error) {
    throw (
      (isError(error) ? declared(errorFor(errors, error)) : undefined) ?? error
    );
  }
}

/**
 * `viaH3` for a bounded trace read: a statement that ran past its time limit becomes the
 * declared UNAVAILABLE (the client narrows the filters).
 */
export async function viaTraceRead<T>(
  errors: BridgeErrors & { UNAVAILABLE: Raise },
  run: () => Promise<T>,
): Promise<T> {
  try {
    return await viaH3(errors, run);
  } catch (error) {
    if (isStatementTimeout(error))
      throw errors.UNAVAILABLE({
        message: "Trace query timed out; narrow the filters",
      });
    throw error;
  }
}
